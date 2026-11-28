package catalogrollout

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPublishedStatusRoundTripIsCompactAndStrict(t *testing.T) {
	status := Status{
		Revision: 7, Request: tr(), State: StateRunning, Phase: PhaseDeployBackend,
		DeploymentID: "deployment_1", UpdatedAt: time.Unix(1234, 0).UTC(),
	}
	description, err := EncodePublishedStatus(status)
	if err != nil || len(description) > 255 {
		t.Fatalf("description=%q err=%v", description, err)
	}
	if strings.ContainsAny(description, "{}:") {
		t.Fatalf("Coolify 4.7.9 rejects the published description: %q", description)
	}
	decoded, ok, err := DecodePublishedStatus(description)
	if err != nil || !ok || decoded.Revision != status.Revision || decoded.Request.RequestID != status.Request.RequestID || decoded.State != status.State || decoded.Phase != status.Phase || decoded.DeploymentID != status.DeploymentID {
		t.Fatalf("decoded=%+v ok=%t err=%v", decoded, ok, err)
	}
	if _, ok, err := DecodePublishedStatus("other"); ok || err != nil {
		t.Fatalf("unexpected decode ok=%t err=%v", ok, err)
	}
	for _, invalid := range []string{
		legacyPublishedStatusPrefix + `{}`,
		legacyPublishedStatusPrefix + `{"q":"` + status.Request.RequestID + `","s":"running","u":1,"extra":true}`,
		PublishedStatusPrefix + `{}`,
		PublishedStatusPrefix + strings.Repeat("x", 300),
	} {
		if _, ok, err := DecodePublishedStatus(invalid); !ok || err == nil {
			t.Fatalf("invalid status accepted: %q", invalid)
		}
	}
}

func TestPublishedStatusRetainsLegacyJSON(t *testing.T) {
	envelope := compactStatus{Revision: 7, RequestID: tr().RequestID, State: StateRunning, Phase: PhaseDeployBackend, UpdatedAt: 1234}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	status, present, err := DecodePublishedStatus(legacyPublishedStatusPrefix + string(data))
	if err != nil || !present || status.State != envelope.State || status.Request.RequestID != envelope.RequestID {
		t.Fatalf("legacy status=%+v present=%t err=%v", status, present, err)
	}
	if _, present, err := DecodePublishedStatus(legacyPublishedStatusPrefix + strings.TrimSuffix(string(data), "}") + `,"extra":true}`); !present || err == nil {
		t.Fatal("legacy unknown fields accepted")
	}
}

func TestDelimitedPublishedStatusIsCanonicalAndPreservesReasons(t *testing.T) {
	status := Status{Revision: 7, Request: tr(), State: StateFailed, Phase: PhaseRollbackBackend,
		DeploymentID: "deployment_1", Reason: "backend_deploy_failed: rollback observation failed", UpdatedAt: time.Unix(1234, 0).UTC()}
	description, err := EncodePublishedStatus(status)
	if err != nil || strings.ContainsAny(description, "{}:") {
		t.Fatalf("description=%q err=%v", description, err)
	}
	decoded, _, err := DecodePublishedStatus(description)
	if err != nil || decoded.Reason != status.Reason {
		t.Fatalf("reason=%q err=%v", decoded.Reason, err)
	}
	for _, invalid := range []string{
		strings.Replace(description, "7/", "07/", 1),
		strings.Replace(description, "failed/", "unknown/", 1),
		strings.Replace(description, "rollback-backend/", "unknown/", 1),
		strings.Replace(description, "@", ":", 1),
		strings.TrimSuffix(description, "1234") + "0",
		"mcp-cr-v9 " + strings.TrimPrefix(description, PublishedStatusPrefix),
	} {
		if _, present, err := DecodePublishedStatus(invalid); !present || err == nil {
			t.Fatalf("invalid encoding accepted: %q", invalid)
		}
	}
}
