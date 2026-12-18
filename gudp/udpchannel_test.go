package gudp

import (
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelConnectBindsLocalAddr(t *testing.T) {
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err, "the peer should listen")
	defer peer.Close()

	reserved, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err, "a free local port should be reserved")
	local := reserved.LocalAddr().(*net.UDPAddr)
	require.NoError(t, reserved.Close(), "the reserved port should be released for the dial")

	ch := &Channel{}
	require.NoError(t, ch.UnsafeConnect(local, peer.LocalAddr()), "the connect should succeed")
	defer ch.UnsafeDisconnect()

	_, err = ch.Conn().Write([]byte("hello"))
	require.NoError(t, err, "the datagram should be sent")
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(5*time.Second)), "the peer read should be bounded")
	data := make([]byte, 16)
	n, from, err := peer.ReadFromUDP(data)
	require.NoError(t, err, "the peer should receive the datagram")
	assert.Equal(t, "hello", string(data[:n]), "the peer should receive the payload")
	assert.Equal(t, local.String(), from.String(), "the peer should see the requested local address")
}
