package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/charle-z/mcp-devbox/internal/catalogrollout"
	"github.com/charle-z/mcp-devbox/internal/frontdoorcoordinator"
)

func TestManagedFrontDoorCoordinatorDispatchPreservesPublishedRequest(t *testing.T) {
	const requestID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	description := `mcp-fdc:v2 {"r":7,"q":"` + requestID + `","t":"c","s":"s","p":"z","u":1785633755}`

	target, gotRequestID, err := managedFrontDoorCoordinatorDispatch(description, true)
	if err != nil {
		t.Fatal(err)
	}
	if target != frontdoorcoordinator.TargetCutover || gotRequestID != requestID {
		t.Fatalf("target=%q request_id=%q", target, gotRequestID)
	}
}

func TestManagedFrontDoorCoordinatorDispatchDefaultsNewWorkerToIdle(t *testing.T) {
	target, requestID, err := managedFrontDoorCoordinatorDispatch("", false)
	if err != nil {
		t.Fatal(err)
	}
	if target != frontdoorcoordinator.TargetIdle || requestID != "" {
		t.Fatalf("target=%q request_id=%q", target, requestID)
	}
}

func TestManagedFrontDoorCoordinatorDispatchRejectsActiveCatalogRollout(t *testing.T) {
	for _, description := range []string{
		catalogDispatchDescription(t, catalogrollout.StateRunning, catalogrollout.PhaseDeployBackend),
		`mcp-cr:v1 {"r":7,"q":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","s":"running","p":"deploy-backend","u":1785633755}`,
	} {
		if _, _, err := managedFrontDoorCoordinatorDispatch(description, true); err == nil || !strings.Contains(err.Error(), "catalog-aware") {
			t.Fatalf("active catalog rollout was not rejected: %v", err)
		}
	}
}

func TestManagedFrontDoorCoordinatorDispatchIgnoresTerminalCatalogRollout(t *testing.T) {
	for _, description := range []string{
		catalogDispatchDescription(t, catalogrollout.StateSucceeded, catalogrollout.PhaseComplete),
		`mcp-cr:v1 {"r":7,"q":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","s":"succeeded","p":"complete","u":1785633755}`,
	} {
		target, requestID, err := managedFrontDoorCoordinatorDispatch(description, true)
		if err != nil || target != frontdoorcoordinator.TargetIdle || requestID != "" {
			t.Fatalf("target=%q request_id=%q err=%v", target, requestID, err)
		}
	}
}

func catalogDispatchDescription(t *testing.T, state catalogrollout.State, phase catalogrollout.Phase) string {
	t.Helper()
	description, err := catalogrollout.EncodePublishedStatus(catalogrollout.Status{
		Revision: 7, Request: catalogrollout.Request{RequestID: strings.Repeat("a", 43)},
		State: state, Phase: phase, UpdatedAt: time.Unix(1785633755, 0).UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return description
}
