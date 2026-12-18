package ghttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp/httpheadername"
	"github.com/yetiz-org/goth-kklogger"
	kkpanic "github.com/yetiz-org/goth-panic"
)

type ServerChannel struct {
	channel.DefaultNetServerChannel
	server       *http.Server
	active       atomic.Bool
	drained      atomic.Bool
	newChChan    chan *serverChannelAccept
	chMap        sync.Map
	maxBodyBytes int64
	// maxInflightBodyBytes is the ParamMaxInflightBodyBytes bound; inflightBodyBytes is how much of it is reserved.
	maxInflightBodyBytes int64
	inflightBodyBytes    atomic.Int64
}

const ConnCtx = "conn"
const ConnChCtx = "conn_ch"

// ErrBindTwice is returned by a Bind of a ServerChannel that is already bound.
var ErrBindTwice = errors.New("bind twice")

func (c *ServerChannel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer c.panicCatch()
	conn := r.Context().Value(ConnCtx)
	if conn == nil {
		kklogger.ErrorJ("ghttp:ServerChannel.ServeHTTP#serve_http!no_conn", "can't get conn")
		return
	}

	v := r.Context().Value(ConnChCtx)
	cch, ok := v.(*Channel)
	if !ok || cch == nil {
		kklogger.ErrorJ("ghttp:ServerChannel.ServeHTTP#serve_http!no_channel", "can't get Channel")
		return
	}

	if c.maxBodyBytes > 0 {
		if r.ContentLength > c.maxBodyBytes {
			// Reject a declared overflow without reading any of the body.
			r.Body = failedBody{ReadCloser: r.Body, err: &http.MaxBytesError{Limit: c.maxBodyBytes}}
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, c.maxBodyBytes)
		}
	}
	request := WrapRequest(cch, r)
	if c.maxInflightBodyBytes > 0 {
		reserved, rejectStatus := c._ReserveBody(w, request)
		if rejectStatus != 0 {
			kklogger.WarnJ("ghttp:ServerChannel.ServeHTTP#serve_http!body_rejected", fmt.Sprintf("conn from %s, target: %s, status: %d", r.RemoteAddr, request.LogURI(), rejectStatus))
			if rejectStatus == http.StatusServiceUnavailable {
				w.Header().Set(httpheadername.RetryAfter, "1")
			}

			// Closing the connection keeps net/http from reading the unread body after the reply.
			if r.ProtoMajor == 1 {
				w.Header().Set(httpheadername.Connection, "close")
			}

			w.WriteHeader(rejectStatus)
			return
		}

		defer c.inflightBodyBytes.Add(-reserved)
	}

	request.bodyBudget.budget = channel.InboundBudgetFor(cch)
	defer request.bodyBudget.release()
	if !cch.bodyGated.Load() {
		// Without a DispatchHandler to answer for the body, reject an unreadable one here as before.
		if err := request.BodyReadError(); err != nil {
			kklogger.WarnJ("ghttp:ServerChannel.ServeHTTP#serve_http!body_read_error", fmt.Sprintf("conn from %s, target: %s, error: %s", r.RemoteAddr, request.LogURI(), err.Error()))
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
			} else {
				w.WriteHeader(http.StatusBadRequest)
			}

			return
		}
	}

	var writer = w
	var pkg = &Pack{
		Request:  request,
		Response: NewResponse(request),
		Params:   map[string]any{},
		Writer:   writer,
	}

	var obj any = pkg
	cch.FireRead(obj)
	cch.FireReadCompleted()
}

// _ReserveBody reserves the ParamMaxInflightBodyBytes share of request's body and returns it, or the status that
// rejects the request when the body cannot fit.
func (c *ServerChannel) _ReserveBody(w http.ResponseWriter, request *Request) (reserved int64, rejectStatus int) {
	bound, length := c.maxInflightBodyBytes, request.ContentLength()
	switch {
	case length == 0, c.maxBodyBytes > 0 && length > c.maxBodyBytes:
		// An empty body holds nothing, and a body over the limit is rejected unread.
		return 0, 0
	case length > bound:
		return 0, http.StatusRequestEntityTooLarge
	case length > 0:
		reserved = length
	case c.maxBodyBytes > 0 && c.maxBodyBytes <= bound:
		reserved = c.maxBodyBytes
	default:
		reserved = bound
		request.rawBody = http.MaxBytesReader(w, request.rawBody, bound)
	}

	for {
		current := c.inflightBodyBytes.Load()
		if current > bound-reserved {
			return 0, http.StatusServiceUnavailable
		}

		if c.inflightBodyBytes.CompareAndSwap(current, current+reserved) {
			return reserved, 0
		}
	}
}

// panicCatch must be deferred directly so its recover sees the panic. It logs only the value's type and the
// stack, since formatting the value could panic again and the value may carry input. ServeHTTP cannot tell
// whether a response has started, so it re-panics http.ErrAbortHandler: net/http then closes the connection
// without logging the value.
func (c *ServerChannel) panicCatch() {
	if v := recover(); v != nil {
		kklogger.ErrorJ("ghttp:ServerChannel.PanicCatch#panic_catch!panic", fmt.Sprintf("panic type: %T\n%s", v, kkpanic.CallStack()))
		panic(http.ErrAbortHandler)
	}
}

func (c *ServerChannel) UnsafeBind(localAddr net.Addr) (rtErr error) {
	var handler http.Handler = c
	if c.Name == "" {
		c.Name = fmt.Sprintf("SERVER_%s", localAddr.String())
	}

	if c.active.Load() {
		rtErr = fmt.Errorf("%s: %w", c.Name, ErrBindTwice)
		kklogger.ErrorJ("ghttp:ServerChannel.bind#bind!bind_twice", rtErr.Error())
		return rtErr
	}

	c.newChChan = make(chan *serverChannelAccept, channel.GetParamIntDefault(c, ParamAcceptWaitCount, 1024))
	c.maxBodyBytes = channel.GetParamInt64Default(c, ParamMaxBodyBytes, 4<<20)
	c.maxInflightBodyBytes = channel.GetParamInt64Default(c, ParamMaxInflightBodyBytes, 0)
	c.server = &http.Server{
		Addr:              localAddr.String(),
		Handler:           handler,
		IdleTimeout:       time.Second * time.Duration(channel.GetParamInt64Default(c, ParamIdleTimeout, 60)),
		ReadTimeout:       time.Second * time.Duration(channel.GetParamInt64Default(c, ParamReadTimeout, 60)),
		ReadHeaderTimeout: time.Second * time.Duration(channel.GetParamInt64Default(c, ParamReadHeaderTimeout, 60)),
		WriteTimeout:      time.Second * time.Duration(channel.GetParamInt64Default(c, ParamWriteTimeout, 60)),
		MaxHeaderBytes:    channel.GetParamIntDefault(c, ParamMaxHeaderBytes, 1024*1024*4),
		ConnState: func(conn net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
			case http.StateActive:
			case http.StateIdle:
			case http.StateHijacked:
				if v, f := c.chMap.LoadAndDelete(conn); f {
					ch := v.(channel.NetChannel)
					kklogger.TraceJ("ghttp:ServerChannel.StateHijacked#state_hijacked!trace", fmt.Sprintf("channel_id: %s", ch.ID()))
				}
			case http.StateClosed:
				if v, f := c.chMap.LoadAndDelete(conn); f {
					ch := v.(channel.NetChannel)
					kklogger.TraceJ("ghttp:ServerChannel.StateClosed#state_closed!trace", fmt.Sprintf("channel_id: %s", ch.ID()))
					if ch.IsActive() {
						ch.Deregister()
					}
				}
			default:
			}
		},
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			var ch = &Channel{}
			c.DeriveNetChildChannel(ch, c, conn)
			ctx = context.WithValue(ctx, ConnCtx, conn)
			ctx = context.WithValue(ctx, ConnChCtx, ch)
			accept := &serverChannelAccept{
				Channel: ch,
				Future:  ch.Pipeline().NewFuture(),
			}

			c.newChChan <- accept
			c.chMap.Store(conn, ch)
			accept.Future.Await()
			return ctx
		},
	}

	// Open the listener synchronously so Bind().Sync() only returns once the
	// port is actually accepting connections; Serve is run in a goroutine.
	listener, err := net.Listen("tcp", c.server.Addr)
	if err != nil {
		return err
	}

	listener = channel.LimitListener(listener, int(channel.GetParamInt64Default(c, channel.ParamMaxConnections, channel.DefaultMaxConnections)))

	c.drained.Store(false)
	c.active.Store(true)
	go c.server.Serve(listener)
	return nil
}

func (c *ServerChannel) UnsafeAccept() (channel.Channel, channel.Future) {
	accept := <-c.newChChan
	return accept.Channel, accept.Future
}

type serverChannelAccept struct {
	channel.Channel
	channel.Future
}

// UnsafeDrain stops accepting connections and waits up to ParamShutdownTimeout seconds for the requests in
// flight to finish, then closes the connections still open. Close calls it before closing the children,
// so a request being served still writes its response.
func (c *ServerChannel) UnsafeDrain() (rtErr error) {
	if !c.active.Load() || !c.drained.CompareAndSwap(false, true) {
		return nil
	}

	timeout := channel.GetParamInt64Default(c, ParamShutdownTimeout, DefaultShutdownTimeout)
	if timeout <= 0 {
		timeout = DefaultShutdownTimeout
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	if err := c.server.Shutdown(ctx); err != nil {
		// Shutdown leaves the connections still serving open when it fails or times out; Close ends them.
		return errors.Join(err, c.server.Close())
	}

	return nil
}

func (c *ServerChannel) UnsafeClose() error {
	if !c.active.Load() {
		return nil
	}

	c.DefaultNetServerChannel.UnsafeClose()
	if err := c.UnsafeDrain(); err != nil {
		kklogger.WarnJ("ghttp:ServerChannel.UnsafeClose#unsafe_close!drain_error", err.Error())
	}

	// Release children whose closed connection has not reported StateClosed yet.
	c.chMap.Range(func(key, value any) bool {
		ch := value.(channel.NetChannel)
		if ch.IsActive() {
			kklogger.TraceJ("ghttp:ServerChannel.UnsafeClose#unsafe_close!force_close", fmt.Sprintf("force closing channel_id: %s", ch.ID()))
			ch.Deregister()
		}

		c.chMap.Delete(key)
		return true
	})

	c.active.Store(false)
	localAddrStr := "unknown"
	if c.LocalAddr() != nil {
		localAddrStr = c.LocalAddr().String()
	}

	kklogger.InfoJ("ghttp:ServerChannel.UnsafeClose#unsafe_close!close", fmt.Sprintf("server %s[%s] closed", c.Name, localAddrStr))
	return nil
}

func (c *ServerChannel) IsActive() bool {
	return c.active.Load()
}

type serverBudgetBody struct {
	io.Reader
	budget   *channel.InboundBudget
	reserved int64
}

func (b *serverBudgetBody) Read(p []byte) (n int, rtErr error) {
	n, rtErr = b.Reader.Read(p)
	if n > 0 {
		if !b.budget.Reserve(int64(n)) {
			return 0, channel.ErrInboundBudget
		}

		b.reserved += int64(n)
	}

	return n, rtErr
}

func (b *serverBudgetBody) release() {
	if b.reserved > 0 {
		b.budget.Release(b.reserved)
		b.reserved = 0
	}
}
