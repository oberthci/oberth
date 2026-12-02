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
		for range 4 {
			releases = append(releases, reserveScaleActor(t, s, c)...)
		}
	}
	first := map[string]func(){}
	for _, kind := range []string{"wait", "native"} {
		held := checkSaturatedSharedPool(t, s, kind)
		first[kind] = held[0]
		releases = append(releases, held...)
	}
	// Release an original floor reservation while shared reservations remain.
	// Its successor must use the vacated shared slot after repeated refusals.
	for _, kind := range []string{"wait", "native"} {
		first[kind]()
		release, err := s.reserveStream(kind, "hog-4")
		if err != nil {
			t.Fatal("refusals poisoned later admission", kind, err)
		}
		releases = append(releases, release)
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

func checkSaturatedSharedPool(t *testing.T, s *Server, kind string) []func() {
	t.Helper()
	releases := fillSharedConnections(t, s, kind)
	for range 80 {
		if _, err := s.reserveStream(kind, "hog-4"); err == nil || err.Error() != refusal(kind+"Installation").Error() {
			t.Fatal("shared pool exceeded", kind, err)
		}
	}
	if s.reservations.counts[kind+":hog-4"] != 20 {
		t.Fatal("global refusal leaked an identity slot", s.reservations.counts)
	}
	// Even a full pool leaves four connections for every other identity.
	for range 4 {
		release, err := s.reserveStream(kind, "extra")
		if err != nil {
			t.Fatal("shared hogs consumed another identity's floor", kind, err)
		}
		releases = append(releases, release)
	}
	if _, err := s.reserveStream(kind, "extra"); err == nil || err.Error() != refusal(kind+"Installation").Error() {
		t.Fatal("fifth connection bypassed shared pool", kind, err)
	}
	if _, err := s.reserveStream(kind, "hog-0"); err == nil || err.Error() != refusal(kind+"Identity").Error() {
		t.Fatal("hog exceeded identity cap", kind, err)
	}
	return releases
}

func fillSharedConnections(t *testing.T, s *Server, kind string) []func() {
	t.Helper()
	var releases []func()
	for i := range 5 {
		count := 64
		if i == 4 {
			count = 20
		}
		for range count {
			release, err := s.reserveStream(kind, fmt.Sprintf("hog-%d", i))
			if err != nil {
				t.Fatal("shared capacity regressed", kind, i, err)
			}
			releases = append(releases, release)
		}
	}
	return releases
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
			if len(releases) != 200 {
				t.Fatal("identity floors lost in admission race", len(releases))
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

func TestSharedConnectionAdmissionRace(t *testing.T) {
	for _, kind := range []string{"wait", "native"} {
		t.Run(kind, func(t *testing.T) {
			s := &Server{config: Config{Capacity: &runtimeconfig.Capacity{ConcurrentRuns: 4}}, reservations: reservations{counts: map[string]int{}}}
			var joined sync.WaitGroup
			releases := make(chan func(), 400)
			for i := range 400 {
				joined.Go(func() {
					release, err := s.reserveStream(kind, fmt.Sprint(i%5))
					if err == nil {
						releases <- release
					}
				})
			}
			joined.Wait()
			close(releases)
			if len(releases) != 276 || s.reservations.counts[kind] != 256 {
				t.Fatal("shared admission raced", len(releases), s.reservations.counts)
			}
			var all []func()
			for release := range releases {
				all = append(all, release)
			}
			drainScaleActors(t, all, &s.reservations)
		})
	}
}
