package sourcedelivery

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"k8s.io/utils/clock"
)

type authorizeErrorCase struct {
	name, code string
	configure  func(*authorizeFixture)
}

func TestAuthorizeReleasesEveryPermitOnError(t *testing.T) {
	for _, test := range []authorizeErrorCase{
		{"missing bearer", "unauthenticated", func(f *authorizeFixture) { f.header = "" }},
		{"auth capacity", "unavailable", func(f *authorizeFixture) { f.holders = 2; f.config.Budgets.Auth = 2 }},
		{"workflow capacity", "unavailable", func(f *authorizeFixture) { f.holders = 2 }},
		{"auth error", "", func(f *authorizeFixture) {
			f.config.Authenticate = func(context.Context, string) (Caller, error) { return Caller{}, f.cause }
		}},
		{"auth phase expiry", "", func(f *authorizeFixture) {
			f.config.Authenticate = func(ctx context.Context, _ string) (Caller, error) {
				<-ctx.Done()
				return Caller{}, ctx.Err()
			}
		}},
		{"invalid caller", "unauthenticated", func(f *authorizeFixture) {
			f.config.Authenticate = func(context.Context, string) (Caller, error) { return Caller{}, nil }
		}},
		{"registration error", "", func(f *authorizeFixture) {
			f.config.BeginDelivery = func(context.Context, Caller) (context.Context, func(), error) { return nil, nil, f.cause }
		}},
		{"lookup error", "", func(*authorizeFixture) {}},
		{"lookup phase expiry", "unavailable", func(f *authorizeFixture) {
			f.config.Run = func(ctx context.Context, _ string) (Run, error) { <-ctx.Done(); return Run{}, ctx.Err() }
		}},
		{"total deadline", "", func(f *authorizeFixture) {
			f.config.Run = func(ctx context.Context, _ string) (Run, error) {
				(clock.RealClock{}).Sleep(10 * time.Minute)
				return Run{}, ctx.Err()
			}
		}},
		{"cancel authentication", "", func(f *authorizeFixture) {
			f.config.Authenticate = func(ctx context.Context, _ string) (Caller, error) { f.cancel(); return Caller{}, ctx.Err() }
		}},
		{"cancel registration", "", func(f *authorizeFixture) {
			f.config.BeginDelivery = func(ctx context.Context, _ Caller) (context.Context, func(), error) {
				f.cancel()
				return nil, nil, ctx.Err()
			}
		}},
		{"cancel lookup", "", func(f *authorizeFixture) {
			f.config.Run = func(ctx context.Context, _ string) (Run, error) { f.cancel(); return Run{}, ctx.Err() }
		}},
		{"binding error", "forbidden", func(f *authorizeFixture) {
			f.config.Run = func(context.Context, string) (Run, error) { return Run{Terminal: true}, nil }
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkAuthorizeCleanup(t, test) })
		})
	}
}

type authorizeFixture struct {
	config  Config
	ctx     context.Context
	cancel  context.CancelFunc
	cause   error
	header  string
	holders int
}

func newAuthorizeFixture(t *testing.T) *authorizeFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	f := &authorizeFixture{ctx: ctx, cancel: cancel, cause: errors.New("authorize dependency failed"), header: "Bearer valid"}
	f.config = Config{Now: (clock.RealClock{}).Now, Permits: &Permits{},
		Budgets: &Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 3, WorkflowWaiters: 16},
		Authenticate: func(context.Context, string) (Caller, error) {
			return Caller{Namespace: "ns", Workflow: "wf", UID: "uid"}, nil
		},
		Run: func(context.Context, string) (Run, error) { return Run{}, f.cause },
	}
	return f
}

func checkAuthorizeCleanup(t *testing.T, test authorizeErrorCase) {
	t.Helper()
	f := newAuthorizeFixture(t)
	defer f.cancel()
	test.configure(f)
	entered, release := make(chan struct{}, f.holders), make(chan struct{})
	if f.holders > 0 {
		f.config.Run = func(context.Context, string) (Run, error) {
			entered <- struct{}{}
			<-release
			return Run{}, f.cause
		}
	}
	s := New(f.config)
	authorize := func() error {
		scope := &deliveryScope{}
		defer scope.close()
		request := LoadRequest{Locator: "run", Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}}
		_, _, _, err := s.authorize(context.WithValue(f.ctx, deliveryScopeID{}, scope), f.header, request)
		return err
	}
	workers := make(chan error, f.holders)
	for range f.holders {
		go func() { workers <- authorize() }()
	}
	for range f.holders {
		<-entered
	}
	err := authorize()
	close(release)
	for range f.holders {
		if err := <-workers; !errors.Is(err, f.cause) {
			t.Errorf("capacity holder: %v", err)
		}
	}
	if err == nil {
		t.Fatal("authorize error exit was not exercised")
	}
	if test.code != "" {
		var failure *Failure
		if !errors.As(err, &failure) || failure.Code != test.code {
			t.Errorf("authorize returned %v, want %s", err, test.code)
		}
	}
	assertAuthorizeReleased(t, s)
}

func assertAuthorizeReleased(t *testing.T, s *Server) {
	t.Helper()
	s.mu.Lock()
	workflows := len(s.workflows)
	s.mu.Unlock()
	if len(s.auth) != 0 || s.config.Permits.Active[Auth].Load() != 0 || workflows != 0 {
		t.Fatalf("authorize leaked capacity: slots=%d permits=%d workflows=%d", len(s.auth), s.config.Permits.Active[Auth].Load(), workflows)
	}
}
