package v221_test

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/shiv3/gocpi/core"
	"github.com/shiv3/gocpi/core/status"
	"github.com/shiv3/gocpi/v221"
	"github.com/stretchr/testify/require"
)

type tailCommands struct {
	mu    sync.Mutex
	tails []string
	got   []v221.CommandResult
}

func (h *tailCommands) PostCommandResult(ctx context.Context, body v221.CommandResult) *status.Error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tails = append(h.tails, core.CallbackTail(ctx))
	h.got = append(h.got, body)
	return nil
}

// ECO-09: the sender can encode an identifier in the response_url it sends.
func TestCommandResultCallbackCarriesResponseURLTail(t *testing.T) {
	h := &tailCommands{}
	srv := core.NewServer()
	v221.RegisterMSP(srv.Mux(), "/ocpi/2.2.1", v221.MSPHandlers{Commands: h})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := v221.NewCommandsSenderClient(core.NewClient(), "http://127.0.0.1:1/never")
	ctx := context.Background()
	commands := ts.URL + "/ocpi/2.2.1/commands"
	result := v221.CommandResult{Result: v221.CommandResultTypeAccepted}

	// The documented default: the bare route still works, tail is empty.
	require.NoError(t, client.PostCommandResult(ctx, commands, result))
	// An identifier chosen by the sender.
	require.NoError(t, client.PostCommandResult(ctx, v221.CommandResponseURL(commands, v221.CommandTypeStartSession, "abc 123"), result))

	require.Equal(t, []string{"", "START_SESSION/abc 123"}, h.tails)
	require.Len(t, h.got, 2)
}

type tailProfiles struct {
	cpSender
	tails []string
}

func (h *tailProfiles) PostChargingProfileCallback(ctx context.Context, body v221.ActiveChargingProfileResult) *status.Error {
	h.tails = append(h.tails, core.CallbackTail(ctx))
	return h.cpSender.PostChargingProfileCallback(ctx, body)
}

func TestChargingProfileCallbackCarriesResponseURLTail(t *testing.T) {
	h := &tailProfiles{}
	srv := core.NewServer()
	v221.RegisterMSP(srv.Mux(), "/ocpi/2.2.1", v221.MSPHandlers{Chargingprofiles: h})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := v221.NewChargingprofilesSenderClient(core.NewClient(), "http://127.0.0.1:1/never")
	ctx := context.Background()
	base := ts.URL + "/ocpi/2.2.1/chargingprofiles"
	body := v221.ClearProfileResult{Result: v221.ChargingProfileResultTypeAccepted}

	require.NoError(t, client.PostChargingProfileCallback(ctx, base+"/response", body))
	require.NoError(t, client.PostChargingProfileCallback(ctx, v221.ChargingProfileResponseURL(base, "req-1"), body))
	require.Equal(t, []string{"", "req-1"}, h.tails)
}

// Sender and receiver of the Commands module can share a mount path.
func TestCommandsSenderAndReceiverShareMountWithTail(t *testing.T) {
	srv := core.NewServer()
	v221.RegisterCommandsSender(srv.Mux(), "/commands", &tailCommands{})
	require.NotPanics(t, func() {
		v221.RegisterCommandsReceiver(srv.Mux(), "/commands", nil)
	})
}
