package gtcp

import (
	"net"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelConnectBindsLocalAddr(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "the peer should listen")
	defer listener.Close()

	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "a free local port should be reserved")
	local := reserved.Addr().(*net.TCPAddr)
	require.NoError(t, reserved.Close(), "the reserved port should be released for the dial")

	ch := &Channel{}
	require.NoError(t, ch.UnsafeConnect(local, listener.Addr()), "the connect should succeed")
	defer ch.UnsafeDisconnect()

	accepted, err := listener.Accept()
	require.NoError(t, err, "the peer should accept the connection")
	defer accepted.Close()

	assert.Equal(t, local.String(), accepted.RemoteAddr().String(), "the peer should see the requested local address")
}
