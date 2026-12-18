package channel

import (
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	concurrent "github.com/yetiz-org/goth-concurrent"
)

func requireDoneFuture(t *testing.T, future Future) {
	t.Helper()

	select {
	case <-future.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("future did not settle")
	}
}

func TestDefaultUnsafeUnsupportedOperationsSettleFuture(t *testing.T) {
	ch := &DefaultChannel{}
	ch.init(ch)

	bindFuture := ch.Bind(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	requireDoneFuture(t, bindFuture)
	assert.ErrorIs(t, bindFuture.Error(), ErrUnsupportedOperation)

	closeFuture := ch.Close()
	requireDoneFuture(t, closeFuture)
	assert.ErrorIs(t, closeFuture.Error(), ErrUnsupportedOperation)
}

type blockingBindChannel struct {
	DefaultChannel
	started   chan struct{}
	releaseCh chan struct{}
}

func (c *blockingBindChannel) UnsafeBind(localAddr net.Addr) error {
	close(c.started)
	<-c.releaseCh
	return nil
}

type blockingConnectChannel struct {
	DefaultChannel
	started   chan struct{}
	releaseCh chan struct{}
}

func (c *blockingConnectChannel) UnsafeConnect(localAddr net.Addr, remoteAddr net.Addr) error {
	close(c.started)
	<-c.releaseCh
	return nil
}

type blockingDisconnectChannel struct {
	DefaultChannel
	started   chan struct{}
	releaseCh chan struct{}
}

func (c *blockingDisconnectChannel) UnsafeDisconnect() error {
	close(c.started)
	<-c.releaseCh
	return nil
}

type blockingCloseChannel struct {
	DefaultChannel
	started   chan struct{}
	releaseCh chan struct{}
}

func (c *blockingCloseChannel) UnsafeClose() error {
	close(c.started)
	<-c.releaseCh
	return nil
}

func TestDefaultUnsafeBusyOperationsSettleSecondFuture(t *testing.T) {
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}

	t.Run("bind", func(t *testing.T) {
		ch := &blockingBindChannel{started: make(chan struct{}), releaseCh: make(chan struct{})}
		ch.init(ch)

		first := ch.Bind(addr)
		<-ch.started
		second := ch.Bind(addr)

		requireDoneFuture(t, second)
		assert.ErrorIs(t, second.Error(), ErrOperationInProgress)

		close(ch.releaseCh)
		requireDoneFuture(t, first)
		require.NoError(t, first.Error())
	})

	t.Run("connect", func(t *testing.T) {
		ch := &blockingConnectChannel{started: make(chan struct{}), releaseCh: make(chan struct{})}
		ch.init(ch)

		first := ch.Connect(nil, addr)
		<-ch.started
		second := ch.Connect(nil, addr)

		requireDoneFuture(t, second)
		assert.ErrorIs(t, second.Error(), ErrOperationInProgress)

		close(ch.releaseCh)
		requireDoneFuture(t, first)
		require.NoError(t, first.Error())
	})

	t.Run("disconnect", func(t *testing.T) {
		ch := &blockingDisconnectChannel{started: make(chan struct{}), releaseCh: make(chan struct{})}
		ch.init(ch)

		first := ch.Disconnect()
		<-ch.started
		second := ch.Disconnect()

		requireDoneFuture(t, second)
		assert.ErrorIs(t, second.Error(), ErrOperationInProgress)

		close(ch.releaseCh)
		requireDoneFuture(t, first)
		require.NoError(t, first.Error())
	})
}

func TestDefaultUnsafeCloseIsIdempotent(t *testing.T) {
	ch := &blockingCloseChannel{started: make(chan struct{}), releaseCh: make(chan struct{})}
	ch.init(ch)
	ch.activeChannel()

	first := ch.Close()
	<-ch.started
	second := ch.Close()

	requireDoneFuture(t, second)
	require.NoError(t, second.Error())

	close(ch.releaseCh)
	requireDoneFuture(t, first)
	require.NoError(t, first.Error())

	third := ch.Close()
	requireDoneFuture(t, third)
	require.NoError(t, third.Error())
}

// _WrappedFuture is a Future that is not a *DefaultFuture, as a caller-supplied future may be.
type _WrappedFuture struct {
	Future
}

var _ErrConnectRefused = errors.New("connect refused")

type _FailingConnectChannel struct {
	DefaultChannel
}

func (c *_FailingConnectChannel) UnsafeConnect(localAddr net.Addr, remoteAddr net.Addr) (rtErr error) {
	return _ErrConnectRefused
}

// A failed Bind or Connect settles a caller-supplied future of any Future type instead of panicking its goroutine.
func TestDefaultUnsafeFailedOperationSettlesForeignFuture(t *testing.T) {
	bound := &pipelineBoundaryChannel{operations: make(chan string, 1), bindError: ErrLocalAddrIsEmpty}
	bound.init(bound)
	bindFuture := &_WrappedFuture{Future: NewFuture(bound)}
	bound.unsafe().Bind(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, bindFuture)
	requireDoneFuture(t, bindFuture)
	assert.ErrorIs(t, bindFuture.Error(), ErrLocalAddrIsEmpty)

	connected := &_FailingConnectChannel{}
	connected.init(connected)
	connectFuture := &_WrappedFuture{Future: NewFuture(connected)}
	connected.unsafe().Connect(nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, connectFuture)
	requireDoneFuture(t, connectFuture)
	assert.ErrorIs(t, connectFuture.Error(), _ErrConnectRefused)
}

var _ErrBoundTwice = errors.New("bound twice")

// _BindOnceChannel binds once and refuses every later Bind, as the server channels refuse a second Bind.
type _BindOnceChannel struct {
	DefaultChannel
	_Bound atomic.Bool
}

func (c *_BindOnceChannel) UnsafeBind(localAddr net.Addr) (rtErr error) {
	if !c._Bound.CompareAndSwap(false, true) {
		return _ErrBoundTwice
	}

	return nil
}

func (c *_BindOnceChannel) UnsafeIsAutoRead() (autoRead bool) {
	return false
}

// A Bind that fails on a channel already serving, such as a second Bind, fails only its own future and leaves the
// channel active.
func TestDefaultUnsafeFailedSecondBindKeepsChannelActive(t *testing.T) {
	ch := &_BindOnceChannel{}
	ch.init(ch)
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}

	first := NewFuture(ch)
	ch.unsafe().Bind(addr, first)
	requireDoneFuture(t, first)
	require.NoError(t, first.Error())
	require.True(t, ch.IsActive())

	second := NewFuture(ch)
	ch.unsafe().Bind(addr, second)
	requireDoneFuture(t, second)
	assert.ErrorIs(t, second.Error(), _ErrBoundTwice)
	assert.True(t, ch.IsActive(), "a failed second Bind deactivated the serving channel")
	assert.False(t, ch.CloseFuture().IsDone())
}

var _ErrBindRefused = errors.New("bind refused")

// _BindFailsOnceChannel refuses its first Bind and accepts the next, as a port that frees up between attempts.
type _BindFailsOnceChannel struct {
	DefaultChannel
	_Attempts atomic.Int32
}

func (c *_BindFailsOnceChannel) UnsafeBind(localAddr net.Addr) (rtErr error) {
	if c._Attempts.Add(1) == 1 {
		return _ErrBindRefused
	}

	return nil
}

func (c *_BindFailsOnceChannel) UnsafeIsAutoRead() (autoRead bool) {
	return false
}

// _BindFromListener binds ch again from a listener of settled, which goth-concurrent calls synchronously while
// settling, and returns the future of that second Bind.
func _BindFromListener(t *testing.T, ch Channel, settled Future, addr net.Addr) (again chan Future) {
	t.Helper()

	again = make(chan Future, 1)
	settled.AddListener(concurrent.NewFutureListener(func(concurrent.Future) {
		future := NewFuture(ch)
		ch.unsafe().Bind(addr, future)
		again <- future
	}))

	return again
}

func _ReceiveFuture(t *testing.T, again chan Future) (future Future) {
	t.Helper()

	select {
	case future = <-again:
	case <-time.After(2 * time.Second):
		t.Fatal("the listener did not bind again")
	}

	requireDoneFuture(t, future)
	return future
}

// A Bind releases its operation before notifying its future, so a listener that binds again reaches the channel
// instead of failing as an operation still in progress.
func TestDefaultUnsafeBindReleasesOperationBeforeNotifying(t *testing.T) {
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}

	t.Run("after a successful Bind", func(t *testing.T) {
		ch := &_BindOnceChannel{}
		ch.init(ch)
		first := NewFuture(ch)
		again := _BindFromListener(t, ch, first, addr)
		ch.unsafe().Bind(addr, first)
		requireDoneFuture(t, first)
		require.NoError(t, first.Error())

		second := _ReceiveFuture(t, again)
		assert.ErrorIs(t, second.Error(), _ErrBoundTwice, "the second Bind did not reach the channel")
		assert.True(t, ch.IsActive(), "a failed second Bind deactivated the serving channel")
	})

	t.Run("after a failed Bind", func(t *testing.T) {
		ch := &_BindFailsOnceChannel{}
		ch.init(ch)
		first := NewFuture(ch)
		again := _BindFromListener(t, ch, first, addr)
		ch.unsafe().Bind(addr, first)
		requireDoneFuture(t, first)
		require.ErrorIs(t, first.Error(), _ErrBindRefused)

		retry := _ReceiveFuture(t, again)
		assert.NoError(t, retry.Error(), "the retry did not reach the channel")
		assert.Equal(t, int32(2), ch._Attempts.Load())
		assert.True(t, ch.IsActive())
	})
}
