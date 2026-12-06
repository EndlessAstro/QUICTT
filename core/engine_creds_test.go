package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/EndlessAstro/QUICTT/core/transport"
)

type fakeMultiProvider struct {
	calls   []int
	failOn  int
	emptyOn int
}

func (f *fakeMultiProvider) GetCredentials(ctx context.Context) (transport.TurnCredentials, error) {
	return f.GetCredentialsForStream(ctx, 1)
}

func (f *fakeMultiProvider) GetCredentialsForStream(ctx context.Context, streamID int) (transport.TurnCredentials, error) {
	f.calls = append(f.calls, streamID)
	if err := ctx.Err(); err != nil {
		// Real providers abort their HTTP call with the context error.
		return transport.TurnCredentials{}, err
	}
	if streamID == f.failOn {
		return transport.TurnCredentials{}, errors.New("vk flood control")
	}
	if streamID == f.emptyOn {
		return transport.TurnCredentials{Username: "u"}, nil
	}
	return transport.TurnCredentials{
		URLs:     []string{fmt.Sprintf("203.0.113.%d:3478", streamID)},
		Username: fmt.Sprintf("user-%d", streamID),
	}, nil
}

func TestStreamCredentialsUsesPerStreamSet(t *testing.T) {
	provider := &fakeMultiProvider{}
	engine := &ClientEngine{}

	first, err := engine.streamCredentials(context.Background(), 1, provider)
	if err != nil {
		t.Fatalf("stream 1: %v", err)
	}
	second, err := engine.streamCredentials(context.Background(), 2, provider)
	if err != nil {
		t.Fatalf("stream 2: %v", err)
	}
	if first.Username == second.Username {
		t.Fatalf("expected distinct credentials, got %q", first.Username)
	}
	if got := fmt.Sprint(provider.calls); got != "[1 2]" {
		t.Fatalf("provider calls = %v", provider.calls)
	}
}

func TestStreamCredentialsRejectsEmptyURLs(t *testing.T) {
	provider := &fakeMultiProvider{emptyOn: 3}
	engine := &ClientEngine{}
	if _, err := engine.streamCredentials(context.Background(), 3, provider); err == nil {
		t.Fatal("expected error for empty URLs")
	}
}

func TestStreamCredentialsWrapsProviderError(t *testing.T) {
	provider := &fakeMultiProvider{failOn: 4}
	engine := &ClientEngine{}
	_, err := engine.streamCredentials(context.Background(), 4, provider)
	if err == nil {
		t.Fatal("expected provider error")
	}
	if !strings.Contains(err.Error(), "stream 4") || !strings.Contains(err.Error(), "flood") {
		t.Fatalf("unexpected error: %v", err)
	}
}

// A broken VK/JSON configuration must never be reported to the user as
// "the TURN relay could not reach the server, open UDP <port>": that advice
// sends them chasing firewalls when the real fix is the profile.
func TestStreamCredentialsMarksProfileErrorsNotNetwork(t *testing.T) {
	engine := &ClientEngine{}
	for name, provider := range map[string]*fakeMultiProvider{
		"provider error": {failOn: 2},
		"empty URLs":     {emptyOn: 2},
	} {
		_, err := engine.streamCredentials(context.Background(), 2, provider)
		if err == nil {
			t.Fatalf("%s: expected error", name)
		}
		if !errors.Is(err, errTurnProfile) {
			t.Fatalf("%s: error %v is not marked as a profile error", name, err)
		}
	}
}

// A cancelled context means the overall connect deadline expired: that is a
// real network timeout and must keep the firewall/port hint.
func TestStreamCredentialsKeepsNetworkErrorsUnmarked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	engine := &ClientEngine{}
	provider := &fakeMultiProvider{failOn: 1}
	_, err := engine.streamCredentials(ctx, 1, provider)
	if err == nil {
		t.Fatal("expected error")
	}
	if errors.Is(err, errTurnProfile) {
		t.Fatalf("cancelled context must stay a network error, got %v", err)
	}
}
