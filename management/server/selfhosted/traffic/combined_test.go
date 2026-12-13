package traffic

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/netbirdio/netbird/client/system"
	flow "github.com/netbirdio/netbird/flow/proto"
	"github.com/netbirdio/netbird/management/server/selfhosted/flowconfig"
	mgmtclient "github.com/netbirdio/netbird/shared/management/client"
	"github.com/netbirdio/netbird/shared/management/http/api"
	"github.com/netbirdio/netbird/shared/management/proto"
)

// TestCombined exercises the real auth middleware, account settings and sync
// streams without installing a client interface or changing host networking.
func TestCombined(t *testing.T) {
	binary := os.Getenv("NETBIRD_SELFHOST_TEST_BINARY")
	if binary == "" {
		t.Skip("set NETBIRD_SELFHOST_TEST_BINARY to the combined management server")
	}
	freeAddress := func() string {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		require.NoError(t, err)
		defer l.Close()
		return l.Addr().String()
	}
	addr := freeAddress()
	_, metrics, err := net.SplitHostPort(freeAddress())
	require.NoError(t, err)
	stun, err := net.ListenPacket("udp4", "127.0.0.1:0")
	require.NoError(t, err)
	_, stunPort, err := net.SplitHostPort(stun.LocalAddr().String())
	require.NoError(t, err)
	require.NoError(t, stun.Close())
	dir := t.TempDir()
	eventsDir := t.TempDir()
	secret := make([]byte, 32)
	_, err = rand.Read(secret)
	require.NoError(t, err)
	encoded := base64.StdEncoding.EncodeToString(secret)
	base := "http://" + addr
	config := "server:\n  listenAddress: " + addr + "\n  exposedAddress: " + base + "\n  metricsPort: " + metrics + "\n  healthcheckAddress: " + freeAddress() +
		"\n  disableAnonymousMetrics: true\n  disableGeoliteUpdate: true\n  logFile: console\n  stunPorts: [" + stunPort + "]\n  dataDir: " + dir +
		"\n  authSecret: " + encoded + "\n  auth:\n    issuer: " + base + "/oauth2\n  store:\n    engine: sqlite\n    encryptionKey: " + encoded + "\n"
	configPath := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(configPath, []byte(config), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	t.Setenv(flowconfig.SigningKeyEnv, encoded)
	t.Setenv(flowconfig.PublicURL, "https://netbird.test")
	receiver, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer receiver.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, receiver, eventsDir) }()
	defer func() { cancel(); require.NoError(t, <-done) }()
	logfile, err := os.Create(filepath.Join(dir, "server.log"))
	require.NoError(t, err)
	defer logfile.Close()
	command := exec.CommandContext(ctx, binary, "--config", configPath)
	command.Env = append(os.Environ(), "NB_SETUP_PAT_ENABLED=true", "NB_DISABLE_GEOLOCATION=true", DataDirEnv+"="+eventsDir)
	command.Stdout, command.Stderr = logfile, logfile
	require.NoError(t, command.Start())
	defer func() {
		cancel()
		_ = command.Wait()
		if t.Failed() {
			logs, _ := os.ReadFile(logfile.Name())
			t.Log(strings.ReplaceAll(string(logs), encoded, "[test secret]"))
		}
	}()

	httpClient := &http.Client{Timeout: 12 * time.Second}
	require.Eventually(t, func() bool {
		resp, err := httpClient.Get(base + "/api/instance")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	}, 35*time.Second, 100*time.Millisecond)
	var token string
	request := func(method, path string, body, out any, expected int) {
		t.Helper()
		b, err := json.Marshal(body)
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(ctx, method, base+"/api"+path, bytes.NewReader(b))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Token "+token)
		}
		res, err := httpClient.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.Equal(t, expected, res.StatusCode, "%s %s: %s", method, path, raw)
		if out != nil {
			require.NoError(t, json.Unmarshal(raw, out))
		}
	}
	request("GET", "/events/network-traffic", nil, nil, 401)
	var setup api.SetupResponse
	request("POST", "/setup", map[string]any{"email": "owner@example.test", "name": "Local test owner", "password": uuid.NewString(), "create_pat": true}, &setup, 200)
	require.NotNil(t, setup.PersonalAccessToken)
	token = *setup.PersonalAccessToken
	var capabilities map[string]bool
	request("GET", "/selfhost/capabilities", nil, &capabilities, 200)
	require.True(t, capabilities["traffic_events"])
	require.False(t, capabilities["local_password_reset"])

	var accounts []struct {
		ID       string         `json:"id"`
		Settings map[string]any `json:"settings"`
	}
	request("GET", "/accounts", nil, &accounts, 200)
	require.Len(t, accounts, 1)
	var key struct {
		Key string `json:"key"`
	}
	request("POST", "/setup-keys", api.CreateSetupKeyRequest{Name: "test", Type: "reusable", ExpiresIn: 3600, AutoGroups: []string{}}, &key, 200)
	require.NotEmpty(t, key.Key)
	connect := func(hostname string) (*mgmtclient.GrpcClient, wgtypes.Key, *system.Info) {
		priv, err := wgtypes.GeneratePrivateKey()
		require.NoError(t, err)
		client, err := mgmtclient.NewClient(ctx, addr, priv, false)
		require.NoError(t, err)
		t.Cleanup(func() { client.Close() })
		info := &system.Info{Hostname: hostname, GoOS: "linux", OS: "Linux", NetbirdVersion: "0.85.0"}
		_, err = client.Register(key.Key, "", info, nil, nil)
		require.NoError(t, err)
		return client, priv.PublicKey(), info
	}
	client, pub, info := connect("existing-device")
	updates := make(chan *proto.SyncResponse, 16)
	go func() {
		_ = client.Sync(ctx, func(context.Context) *system.Info { return info }, func(msg *proto.SyncResponse) error {
			select {
			case updates <- msg:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	waitFlow := func(enabled bool) *proto.FlowConfig {
		t.Helper()
		for {
			select {
			case v := <-updates:
				if f := v.GetNetbirdConfig().GetFlow(); f != nil && f.GetEnabled() == enabled {
					return f
				}
			case <-ctx.Done():
				t.Fatal("timed out waiting for live flow configuration")
			}
		}
	}
	waitFlow(false)
	settings := accounts[0].Settings
	extra, _ := settings["extra"].(map[string]any)
	if extra == nil {
		extra = map[string]any{}
	}
	extra["peer_approval_enabled"] = true
	extra["network_traffic_logs_enabled"] = true
	settings["extra"] = extra
	request("PUT", "/accounts/"+accounts[0].ID, map[string]any{"settings": settings}, nil, 200)
	cfg := waitFlow(true)
	pending, _, pendingInfo := connect("pending-device")
	initial := make(chan *proto.SyncResponse, 1)
	pendingCtx, stopPending := context.WithCancel(ctx)
	defer stopPending()
	go func() {
		_ = pending.Sync(pendingCtx, func(context.Context) *system.Info { return pendingInfo }, func(msg *proto.SyncResponse) error {
			select {
			case initial <- msg:
				return nil
			case <-pendingCtx.Done():
				return pendingCtx.Err()
			}
		})
	}()
	select {
	case state := <-initial:
		require.Empty(t, state.GetNetworkMap().GetRemotePeers())
		require.Empty(t, state.GetNetworkMap().GetRoutes())
	case <-ctx.Done():
		t.Fatal("timed out waiting for pending device's network map")
	}
	var peers []struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		IP               string `json:"ip"`
		ApprovalRequired bool   `json:"approval_required"`
	}
	request("GET", "/peers", nil, &peers, 200)
	require.Len(t, peers, 2)
	var src netip.Addr
	for _, p := range peers {
		if p.Name == "existing-device" {
			require.False(t, p.ApprovalRequired)
			src = netip.MustParseAddr(p.IP)
			require.Equal(t, p.ID, cfg.GetTokenPayload())
		} else {
			require.True(t, p.ApprovalRequired)
			request("PUT", "/peers/"+p.ID, map[string]any{"name": p.Name, "approval_required": false}, nil, 200)
			var updated struct {
				ApprovalRequired bool `json:"approval_required"`
			}
			request("GET", "/peers/"+p.ID, nil, &updated, 200)
			require.False(t, updated.ApprovalRequired)
		}
	}
	require.True(t, src.IsValid())
	conn, err := grpc.NewClient(receiver.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	defer conn.Close()
	stream, err := flow.NewFlowServiceClient(conn).Events(metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+cfg.GetTokenSignature()+"."+cfg.GetTokenPayload()))
	require.NoError(t, err)
	require.NoError(t, stream.Send(&flow.FlowEvent{IsInitiator: true}))
	ack, err := stream.Recv()
	require.NoError(t, err)
	require.True(t, ack.GetIsInitiator())
	id := uuid.New()
	require.NoError(t, stream.Send(&flow.FlowEvent{EventId: id[:], PublicKey: pub[:], Timestamp: timestamppb.Now(), FlowFields: &flow.FlowFields{
		FlowId: id[:], SourceIp: src.AsSlice(), DestIp: []byte{10, 99, 0, 4}, Direction: flow.Direction_EGRESS, Protocol: 6, NumOfStarts: 1,
	}}))
	ack, err = stream.Recv()
	require.NoError(t, err)
	require.Equal(t, id[:], ack.EventId)
	var page struct {
		Total int `json:"total_records"`
	}
	request("GET", "/events/network-traffic?search=existing-device", nil, &page, 200)
	require.Equal(t, 1, page.Total)
}
