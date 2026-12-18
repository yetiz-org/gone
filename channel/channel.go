package channel

import (
	"fmt"
	"net"
	"sync"
	"sync/atomic"

	base62 "github.com/yetiz-org/goth-base62"
	concurrent "github.com/yetiz-org/goth-concurrent"

	"github.com/google/uuid"
)

type Channel interface {
	Serial() uint64
	ID() string
	Init() Channel
	Pipeline() Pipeline
	CloseFuture() Future
	Bind(localAddr net.Addr) Future
	Close() Future
	Connect(localAddr net.Addr, remoteAddr net.Addr) Future
	Disconnect() Future
	Deregister() Future
	Read() Channel
	FireRead(obj any) Channel
	FireReadCompleted() Channel
	Write(obj any) Future
	IsActive() bool
	SetParam(key ParamKey, value any)
	Param(key ParamKey) any
	Params() *Params
	Parent() ServerChannel
	LocalAddr() net.Addr
	init(channel Channel)
	unsafe() Unsafe
	setLocalAddr(addr net.Addr)
	activeChannel()
	inactiveChannel() (success bool, future concurrent.Future)
	setPipeline(pipeline Pipeline)
	setUnsafe(unsafe Unsafe)
	setParent(channel ServerChannel)
	setCloseFuture(future Future)
	release()
}

type UnsafeRead interface {
	UnsafeIsAutoRead() bool
	UnsafeRead() (any, error)
}

type UnsafeBind interface {
	UnsafeBind(localAddr net.Addr) error
}

type UnsafeAccept interface {
	UnsafeAccept() (Channel, Future)
}

type UnsafeClose interface {
	UnsafeClose() error
}

// UnsafeDrain is implemented by a server channel that owns its connections' lifecycle, such as an HTTP
// server. Close calls it before closing the children, so the channel can stop accepting and let the work
// in flight finish while the children are still active.
type UnsafeDrain interface {
	UnsafeDrain() error
}

type UnsafeWrite interface {
	UnsafeWrite(obj any) error
}

type UnsafeConnect interface {
	UnsafeConnect(localAddr net.Addr, remoteAddr net.Addr) error
}

type UnsafeDisconnect interface {
	UnsafeDisconnect() error
}

var ErrNotActive = fmt.Errorf("channel not active")
var ErrNilObject = fmt.Errorf("nil object")
var ErrUnknownObjectType = fmt.Errorf("unknown object type")
var ErrReadError = fmt.Errorf("read error")
var ErrSkip = fmt.Errorf("skip")

var IDEncoder = base62.FlipEncoding

// Use atomic counter to avoid test interference and ensure thread safety
var globalSerialSequence = uint64(0)

// ResetSerialSequenceForTesting resets the global serial sequence counter for test isolation
// This should only be called from test code to ensure test independence
func ResetSerialSequenceForTesting() {
	atomic.StoreUint64(&globalSerialSequence, 0)
}

type DefaultChannel struct {
	id          string
	serial      uint64
	Name        string
	alive       concurrent.Future
	params      Params
	localAddr   net.Addr
	pipeline    Pipeline
	_unsafe     Unsafe
	parent      ServerChannel
	closeFuture Future
	aliveMu     sync.RWMutex // Protect concurrent access to alive field
	addrMu      sync.RWMutex // Protect concurrent access to localAddr field
	// _InactiveMu serializes activation and teardown: a teardown completes the alive future it read, and a
	// concurrent inactiveChannel waits for the handlers of the one that won. aliveMu is not held while those
	// handlers run, so they can still call IsActive.
	_InactiveMu sync.Mutex
}

func (c *DefaultChannel) Serial() uint64 {
	return c.serial
}

func (c *DefaultChannel) ID() string {
	return c.id
}

func (c *DefaultChannel) Init() Channel {
	c.init(c)
	return c
}

func (c *DefaultChannel) Pipeline() Pipeline {
	return c.pipeline
}

func (c *DefaultChannel) CloseFuture() Future {
	return c.closeFuture
}

func (c *DefaultChannel) Bind(localAddr net.Addr) Future {
	pipeline := c.Pipeline()
	future := pipeline.Bind(localAddr)
	return future
}

func (c *DefaultChannel) Close() Future {
	return c.Pipeline().Close()
}

func (c *DefaultChannel) Connect(localAddr net.Addr, remoteAddr net.Addr) Future {
	return c.Pipeline().Connect(localAddr, remoteAddr)
}

func (c *DefaultChannel) Disconnect() Future {
	return c.Pipeline().Disconnect()
}

func (c *DefaultChannel) Deregister() Future {
	return c.Pipeline().Deregister()
}

func (c *DefaultChannel) Read() Channel {
	c.Pipeline().Read()
	return c
}

func (c *DefaultChannel) FireRead(obj any) Channel {
	c.Pipeline().fireRead(obj)
	return c
}

func (c *DefaultChannel) FireReadCompleted() Channel {
	c.Pipeline().fireReadCompleted()
	return c
}

func (c *DefaultChannel) Write(obj any) Future {
	return c.Pipeline().Write(obj)
}

func (c *DefaultChannel) IsActive() bool {
	c.aliveMu.RLock()
	alive := c.alive
	c.aliveMu.RUnlock()
	return alive != nil && !alive.IsDone()
}

func (c *DefaultChannel) SetParam(key ParamKey, value any) {
	c.params.Store(key, value)
}

func (c *DefaultChannel) Param(key ParamKey) any {
	if v, f := c.params.Load(key); f {
		return v
	}

	return nil
}

func (c *DefaultChannel) Params() *Params {
	return &c.params
}

func (c *DefaultChannel) Parent() ServerChannel {
	return c.parent
}

func (c *DefaultChannel) LocalAddr() net.Addr {
	c.addrMu.RLock()
	addr := c.localAddr
	c.addrMu.RUnlock()
	return addr
}

func (c *DefaultChannel) init(channel Channel) {
	u := uuid.New()
	c.id = IDEncoder.EncodeToString(u[:])
	c.serial = atomic.AddUint64(&globalSerialSequence, 1)
	c.setPipeline(_NewDefaultPipeline(channel))
	c.setCloseFuture(c.Pipeline().NewFuture())
}

func (c *DefaultChannel) unsafe() Unsafe {
	return c._unsafe
}

func (c *DefaultChannel) setLocalAddr(addr net.Addr) {
	c.addrMu.Lock()
	c.localAddr = addr
	c.addrMu.Unlock()
}

func (c *DefaultChannel) activeChannel() {
	c._InactiveMu.Lock()
	c.aliveMu.Lock()
	c.alive = concurrent.NewFuture()
	c.aliveMu.Unlock()
	c._InactiveMu.Unlock()
	c.Pipeline().fireActive()
	c.Read()
}

func (c *DefaultChannel) inactiveChannel() (success bool, future concurrent.Future) {
	c._InactiveMu.Lock()
	c.aliveMu.Lock()
	alive := c.alive
	if alive != nil {
		c.aliveMu.Unlock()
		defer c._InactiveMu.Unlock()
		if alive.Completable().Complete(c) {
			cu := c
			rf := alive.Chainable().Then(func(parent concurrent.Future) any {
				// if server channel, wait all child channels be closed.
				if sch, ok := cu.Pipeline().Channel().(ServerChannel); ok {
					sch.waitChildren()
				}

				cu.Pipeline().fireInactive()
				cu.Pipeline().fireUnregistered()
				if _, ok := cu.Pipeline().Channel().(ServerChannel); !ok {
					cu.CloseFuture().Completable().Complete(cu)
				}

				cu.release()
				return cu
			})
			return true, rf
		}
	} else {
		c.alive = concurrent.NewFailedFuture(ErrNotActive)
		c.aliveMu.Unlock()
		c._InactiveMu.Unlock()
		c.Pipeline().fireUnregistered()
	}

	return false, concurrent.NewCompletedFuture(c)
}

func (c *DefaultChannel) setPipeline(pipeline Pipeline) {
	c.pipeline = pipeline
}

func (c *DefaultChannel) setUnsafe(unsafe Unsafe) {
	c._unsafe = unsafe
}

func (c *DefaultChannel) setParent(channel ServerChannel) {
	c.parent = channel
}

func (c *DefaultChannel) setCloseFuture(future Future) {
	c.closeFuture = future
}

func (c *DefaultChannel) release() {
	if c.Parent() != nil {
		c.Parent().releaseChild(c)
	}
}

func (c *DefaultChannel) UnsafeWrite(obj any) error {
	return nil
}

func (c *DefaultChannel) UnsafeIsAutoRead() bool {
	return true
}

func (c *DefaultChannel) UnsafeRead() (any, error) {
	return nil, nil
}

func (c *DefaultChannel) UnsafeDisconnect() error {
	return nil
}

func (c *DefaultChannel) UnsafeConnect(localAddr net.Addr, remoteAddr net.Addr) error {
	return nil
}
