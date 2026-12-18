package ghttp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/yetiz-org/gone/channel"
	"github.com/yetiz-org/gone/ghttp/httpstatus"
	kklogger "github.com/yetiz-org/goth-kklogger"
)

type _NotImplementedPutTask struct {
	DefaultHTTPHandlerTask
}

func (t *_NotImplementedPutTask) Put(ctx channel.HandlerContext, req *Request, resp *Response, params map[string]any) (errResponse ErrorResponse) {
	return NotImplemented
}

// A NotImplemented answer outside the Index/Create fallbacks, and an unknown method, reach the client as 501.
func TestDispatchNotImplementedAnswers501(t *testing.T) {
	tests := []struct {
		_Name       string
		_Method     string
		_Target     string
		_WantStatus int
		_WantError  bool
	}{
		{_Name: "task returns NotImplemented", _Method: MethodPut, _Target: "/items/1", _WantStatus: httpstatus.NotImplemented, _WantError: true},
		{_Name: "unknown method", _Method: "FOO", _Target: "/items/1", _WantStatus: httpstatus.NotImplemented, _WantError: true},
		{_Name: "Index falls back to Get", _Method: MethodGet, _Target: "/items", _WantStatus: httpstatus.OK},
		{_Name: "Create falls back to Post", _Method: MethodPost, _Target: "/items", _WantStatus: httpstatus.OK},
	}

	for _, tt := range tests {
		t.Run(tt._Name, func(t *testing.T) {
			ch := &channel.DefaultChannel{}
			ch.Init()
			ctx := channel.NewMockHandlerContext()
			ctx.On("Channel").Return(ch)
			handler := NewDispatchHandler(NewSimpleRoute().SetEndpoint("/items", &_NotImplementedPutTask{}))

			pack := handler.Dispatch(ctx, httptest.NewRequest(tt._Method, tt._Target, nil), nil)

			require.NotNil(t, pack)
			assert.Equal(t, tt._WantStatus, pack.Response.StatusCode())
			if tt._WantError {
				body := map[string]any{}
				require.NoError(t, json.Unmarshal(pack.Response.Body().Bytes(), &body))
				assert.Equal(t, "not_implemented", body["error"])
			} else {
				assert.Zero(t, pack.Response.Body().ReadableBytes(), "the fallback must reach the default Get/Post")
			}
		})
	}
}

type _NilBodyTask struct {
	DefaultHTTPHandlerTask
}

func (t *_NilBodyTask) Get(ctx channel.HandlerContext, req *Request, resp *Response, params map[string]any) (errResponse ErrorResponse) {
	if status, err := strconv.Atoi(t.GetID("nil", params)); err == nil {
		resp.SetStatusCode(status)
	}

	resp.SetBody(nil)
	return nil
}

// SetBody(nil) leaves an empty body, so the response is still written with its status and default body.
func TestResponseSetNilBodyIsWritten(t *testing.T) {
	addr := startTestServer(t, nil, NewSimpleRoute().SetEndpoint("/nil", &_NilBodyTask{}), true)
	client := &http.Client{Timeout: 3 * time.Second}
	for _, tt := range []struct {
		_Status   int
		_WantBody string
	}{
		{_Status: http.StatusOK, _WantBody: ""},
		{_Status: http.StatusNotFound, _WantBody: "404 Not Found\n"},
	} {
		resp, err := client.Get(fmt.Sprintf("http://%s/nil/%d", addr, tt._Status))
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		require.NoError(t, err)
		assert.Equal(t, tt._Status, resp.StatusCode)
		assert.Equal(t, tt._WantBody, string(body))
	}
}

// _ServeErrorLogCapture passes each error log line to a channel, dropping lines when it is full.
type _ServeErrorLogCapture struct {
	_Lines chan string
}

func (h *_ServeErrorLogCapture) Trace(args ...any) {}

func (h *_ServeErrorLogCapture) Debug(args ...any) {}

func (h *_ServeErrorLogCapture) Info(args ...any) {}

func (h *_ServeErrorLogCapture) Warn(args ...any) {}

func (h *_ServeErrorLogCapture) Error(args ...any) {
	select {
	case h._Lines <- fmt.Sprint(args...):
	default:
	}
}

// A panic in ServeHTTP's own code is logged by type and stack, never by value, and aborts the connection.
func TestServeHTTPPanicAbortsWithoutLoggingValue(t *testing.T) {
	capture := &_ServeErrorLogCapture{_Lines: make(chan string, 64)}
	kklogger.SetLoggerHooks([]kklogger.LoggerHook{capture})
	t.Cleanup(func() { kklogger.SetLoggerHooks(nil) })
	secret := "token=" + strconv.FormatInt(time.Now().UnixNano(), 36)
	previous := TrustForwardedFor
	TrustForwardedFor = func(peer net.IP) (trusted bool) { panic(secret) }
	t.Cleanup(func() { TrustForwardedFor = previous })
	req := httptest.NewRequest(MethodGet, "/", nil)
	ctx := context.WithValue(context.WithValue(req.Context(), ConnCtx, "conn"), ConnChCtx, &Channel{})

	recovered := func() (v any) {
		defer func() { v = recover() }()
		(&ServerChannel{}).ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
		return nil
	}()

	assert.Equal(t, http.ErrAbortHandler, recovered, "net/http must abort the connection without logging the value")
	deadline := time.After(2 * time.Second)
	for {
		select {
		case line := <-capture._Lines:
			if !strings.Contains(line, "ServerChannel.PanicCatch") {
				continue
			}

			assert.Contains(t, line, "string")
			assert.Contains(t, line, "TestServeHTTPPanicAbortsWithoutLoggingValue", "the log carries the panicking stack")
			assert.NotContains(t, line, secret)
			return
		case <-deadline:
			t.Fatal("the panic was not logged")
		}
	}
}

// A second Bind fails with ErrBindTwice instead of exiting the process, the first server keeps serving, and Close still
// frees the port.
func TestServerChannelBindTwiceReturnsError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().(*net.TCPAddr)
	require.NoError(t, listener.Close())
	bootstrap := channel.NewServerBootstrap()
	bootstrap.ChannelType(&ServerChannel{})
	bootstrap.ChildHandler(channel.NewInitializer(func(ch channel.Channel) {
		ch.Pipeline().AddLast("DISPATCHER", NewDispatchHandler(NewSimpleRoute().SetEndpoint("/", &DefaultHTTPHandlerTask{})))
	}))
	serverCh := bootstrap.Bind(addr).Sync().Channel()
	resp, err := http.Get("http://" + addr.String() + "/")
	require.NoError(t, err)
	resp.Body.Close()

	second := serverCh.Bind(addr).Sync()

	require.True(t, second.IsFail(), "the second Bind must fail")
	assert.ErrorIs(t, second.Error(), ErrBindTwice)
	resp, err = (&http.Client{Timeout: 3 * time.Second}).Get("http://" + addr.String() + "/")
	require.NoError(t, err, "the first server must keep serving after the failed second Bind")
	resp.Body.Close()
	require.True(t, serverCh.Close().Sync().IsSuccess())
	relisten, err := net.Listen("tcp", addr.String())
	require.NoError(t, err, "Close must free the port")
	require.NoError(t, relisten.Close())
}

// DispatchAcceptance.IsIndex reads the bool the dispatcher stores.
func TestDispatchAcceptanceIsIndex(t *testing.T) {
	acceptance := &DispatchAcceptance{}
	var index, item, missing any
	require.NotPanics(t, func() {
		index = acceptance.IsIndex(map[string]any{"[gone-http]is_index": true})
		item = acceptance.IsIndex(map[string]any{"[gone-http]is_index": false})
		missing = acceptance.IsIndex(map[string]any{})
	})
	assert.Equal(t, true, index)
	assert.Equal(t, false, item)
	assert.Equal(t, false, missing)
}

// An endpoint takes one id segment; a deeper path falls back to its wildcard child.
func TestSimpleRouteEndpointFallsBackToWildcard(t *testing.T) {
	files, wildcard := newMockHandler("files"), newMockHandler("wildcard")
	route := NewSimpleRoute().SetEndpoint("/files", files).SetEndpoint("/files/*", wildcard).SetEndpoint("/plain", newMockHandler("plain"))
	braced := NewSimpleRoute().SetEndpoint("/docs/{doc}", newMockHandler("doc")).SetEndpoint("/docs/*", wildcard)

	node, params, _ := route.RouteNode("/files/x")
	require.NotNil(t, node)
	assert.Equal(t, files, node.HandlerTask(), "one segment stays the endpoint id")
	assert.Equal(t, "x", params["[gone-http]files_id"])

	node, params, _ = route.RouteNode("/files/a/b")
	require.NotNil(t, node)
	assert.Equal(t, wildcard, node.HandlerTask())
	assert.Equal(t, "a/b", params["*"])

	node, _, _ = route.RouteNode("/plain/a/b")
	assert.Nil(t, node, "an endpoint without a wildcard still does not match a deeper path")

	node, params, _ = braced.RouteNode("/docs/a/b")
	require.NotNil(t, node)
	assert.Equal(t, wildcard, node.HandlerTask())
	assert.Equal(t, "a/b", params["*"])
	assert.NotContains(t, params, "[gone-http]p:doc", "the wildcard match carries no endpoint id")
}
