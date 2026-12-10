package server

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/fatedier/frp/client"
	"github.com/fatedier/frp/pkg/config/source"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/policy/security"
	"github.com/fatedier/frp/server/ports"
)

func TestSupportSessionRelay(t *testing.T) {
	origin, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer origin.Close()
	go func() {
		for {
			conn, err := origin.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(conn, "support")
			_ = conn.Close()
		}
	}()

	cfg := &v1.ServerConfig{BindAddr: "127.0.0.1", ProxyBindAddr: "127.0.0.1"}
	cfg.BindPort = testAvailablePort(t)
	cfg.Auth.Token = "the-existing-deployment-wide-token"
	cfg.Transport.TLS.Force = true
	cfg.Complete()
	filename := filepath.Join(t.TempDir(), "sessions.json")
	const id = "8a0595287490ee7d2286835a7ee96271"
	token := strings.Repeat("a", 64)
	state, err := json.Marshal(map[string]any{id: map[string]any{
		"id": id, "state": "approved", "relay_port": cfg.BindPort,
		"expires_at": time.Now().Add(time.Minute), "relay_resume_token": token,
	}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filename, state, 0600))
	t.Setenv("KNOCK_RELAY_STATE_FILE", filename)

	svr, err := NewService(cfg)
	require.NoError(t, err)
	go svr.Run(t.Context())
	defer svr.Close()

	newProxy := func(name string) *v1.TCPProxyConfig {
		cfg := &v1.TCPProxyConfig{}
		cfg.Name = name
		cfg.Type = "tcp"
		cfg.LocalIP = "127.0.0.1"
		cfg.LocalPort = origin.Addr().(*net.TCPAddr).Port
		cfg.Metadatas = map[string]string{ports.SupportCredentialMetadata: token}
		return cfg
	}
	// The leased port manager picks its own support ports for a new session.
	configs := source.NewConfigSource()
	require.NoError(t, configs.ReplaceAll([]v1.ProxyConfigurer{
		newProxy("knock-" + id),
		newProxy("knock-" + id + "-web"),
		newProxy("unrelated"),
	}, nil))
	cc := &v1.ClientCommonConfig{ServerAddr: cfg.BindAddr, ServerPort: cfg.BindPort, ClientID: supportClientPrefix + id}
	cc.Transport.WireProtocol = "v2"
	cc.Auth = v1.AuthClientConfig{Method: v1.AuthMethodToken, Token: token,
		AdditionalScopes: []v1.AuthScope{v1.AuthScopeHeartBeats, v1.AuthScopeNewWorkConns}}
	require.NoError(t, cc.Complete())
	frpc, err := client.NewService(client.ServiceOptions{
		Common: cc, ConfigSourceAggregator: source.NewAggregator(configs), UnsafeFeatures: security.NewUnsafeFeatures(nil),
	})
	require.NoError(t, err)
	go func() { _ = frpc.Run(t.Context()) }()
	defer frpc.Close()

	for _, name := range []string{"knock-" + id, "knock-" + id + "-web"} {
		var port string
		require.Eventually(t, func() bool {
			status, ok := frpc.StatusExporter().GetProxyStatus(name)
			if !ok {
				return false
			}
			_, port, _ = net.SplitHostPort(status.RemoteAddr)
			return port != ""
		}, 5*time.Second, 20*time.Millisecond)
		numeric, _ := strconv.Atoi(port)
		require.GreaterOrEqual(t, numeric, 28000)
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second)
		require.NoError(t, err)
		require.NoError(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
		content, err := io.ReadAll(conn)
		_ = conn.Close()
		require.NoError(t, err)
		require.Equal(t, "support", string(content))
	}
	require.False(t, svr.pxyManager.Exist("unrelated"))
}

func testAvailablePort(t *testing.T) int {
	t.Helper()
	conn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer conn.Close()
	return conn.Addr().(*net.TCPAddr).Port
}
