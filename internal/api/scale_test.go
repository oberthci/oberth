package api

import (
	"fmt"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runtimeconfig"
)

// Admission capacity, not a latency or installation load qualification.
func TestActorScaleBudgets(t *testing.T) {
	for _, size := range []int{4, 30, 100} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			checkActorScaleBudgets(t, size)
		})
	}
}

func checkActorScaleBudgets(t *testing.T, size int) {
	t.Helper()
	s := &Server{config: Config{Capacity: &runtimeconfig.Capacity{ConcurrentRuns: size}}, reservations: reservations{counts: map[string]int{}}}
	var releases []func()
	for i := range size {
		c := apicontract.Caller{CredentialID: fmt.Sprint(i)}
		c.Actor.Identity = fmt.Sprintf("agent-%d", i)
		releases = append(releases, reserveScaleActor(t, s, c)...)
	}
	c := apicontract.Caller{CredentialID: "coordinator"}
	c.Actor.Identity = "coordinator"
	for range 64 {
		releases = append(releases, reserveScaleActor(t, s, c)...)
	}
	c.CredentialID = "rotated"
	for _, kind := range []string{"wait", "native"} {
		if _, err := s.reserveStream(kind, c.Actor.Identity); err == nil || err.Error() != refusal(kind+"Identity").Error() {
			t.Fatal("identity share exceeded while others are present", kind, err)
		}
	}
	for _, kind := range []string{"wait", "native"} {
		if _, err := s.reserveStream(kind, "extra"); err == nil || err.Error() != refusal(kind+"Installation").Error() {
			t.Fatal("N+1 admitted", kind, err)
		}
		if s.reservations.counts[kind+":extra"] != 0 {
			t.Fatal("global refusal leaked an identity slot")
		}
	}
	drainScaleActors(t, releases, &s.reservations)
	for _, kind := range []string{"wait", "native"} {
		release, err := s.reserveStream(kind, "extra")
		if err != nil {
			t.Fatal("released capacity unavailable", err)
		}
		release()
	}
}

func reserveScaleActor(t *testing.T, s *Server, c apicontract.Caller) []func() {
	t.Helper()
	var releases []func()

	release, err := s.reserveCall(c, apicontract.Metadata{LongPoll: true})
	if err != nil {
		t.Fatal(err)
	}
	releases = append(releases, release)
	release, err = s.reserveStream("native", c.Actor.Identity)
	if err != nil {
		t.Fatal(err)
	}
	releases = append(releases, release)
	return releases
}

func drainScaleActors(t *testing.T, releases []func(), r *reservations) {
	t.Helper()
	var joined sync.WaitGroup
	for _, release := range releases {
		for range 2 {
			joined.Go(release)
		}
	}
	joined.Wait()
	if len(r.counts) != 0 {
		t.Fatal("release did not drain exactly once", r.counts)
	}
}

func TestActorScaleAdmissionRace(t *testing.T) {
	for _, kind := range []string{"wait", "native"} {
		t.Run(kind, func(t *testing.T) {
			s := &Server{config: Config{Capacity: &runtimeconfig.Capacity{ConcurrentRuns: 100}}, reservations: reservations{counts: map[string]int{}}}
			var joined sync.WaitGroup
			releases := make(chan func(), 200)
			for i := range 200 {
				joined.Go(func() {
					release, err := s.reserveStream(kind, fmt.Sprint(i))
					if err == nil {
						releases <- release
					}
				})
			}
			joined.Wait()
			close(releases)
			if len(releases) != 164 {
				t.Fatal("global admission race", len(releases))
			}
			var all []func()
			for release := range releases {
				all = append(all, release)
			}
			drainScaleActors(t, all, &s.reservations)
		})
	}
}

func TestIdentityShareLeavesRoomForOtherClients(t *testing.T) {
	s := &Server{config: Config{Capacity: &runtimeconfig.Capacity{ConcurrentRuns: 4}}, reservations: reservations{counts: map[string]int{}}}
	other := apicontract.Caller{}
	other.Actor.Identity = "other"
	releases := reserveScaleActor(t, s, other)
	defer func() { drainScaleActors(t, releases, &s.reservations) }()
	owner := apicontract.Caller{}
	owner.Actor.Identity = "coordinator"
	for range 64 {
		releases = append(releases, reserveScaleActor(t, s, owner)...)
	}
	for _, kind := range []string{"wait", "native"} {
		if _, err := s.reserveStream(kind, owner.Actor.Identity); err == nil || err.Error() != refusal(kind+"Identity").Error() {
			t.Fatal("identity share exceeded with global room", kind, err)
		}
	}
	other.Actor.Identity = "another"
	releases = append(releases, reserveScaleActor(t, s, other)...)
}
