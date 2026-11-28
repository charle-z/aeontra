package catalogrollout

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const PublishedStatusPrefix = "mcp-cr-v2 "
const legacyPublishedStatusPrefix = "mcp-cr:v1 "
const maxPublishedStatusLength = 255

var publishedReasonPattern = regexp.MustCompile(`^[a-z0-9_: -]{0,96}$`)
var publishedDeploymentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)

type compactStatus struct {
	Revision     uint64 `json:"r"`
	RequestID    string `json:"q"`
	State        State  `json:"s"`
	Phase        Phase  `json:"p,omitempty"`
	DeploymentID string `json:"d,omitempty"`
	Reason       string `json:"x,omitempty"`
	UpdatedAt    int64  `json:"u"`
}

func EncodePublishedStatus(status Status) (string, error) {
	if status.State == StateIdle || status.Request.RequestID == "" || status.UpdatedAt.IsZero() {
		return "", errors.New("catalog rollout status is not publishable")
	}
	if !publishedDeploymentPattern.MatchString(status.DeploymentID) || !publishedReasonPattern.MatchString(status.Reason) {
		return "", errors.New("catalog rollout status contains an invalid bounded field")
	}
	if !requestPattern.MatchString(status.Request.RequestID) || status.UpdatedAt.Unix() <= 0 {
		return "", errors.New("catalog rollout status identity or time is invalid")
	}
	switch status.State {
	case StateQueued, StateRunning, StateCompensating, StateSucceeded, StateFailed:
	default:
		return "", errors.New("catalog rollout state is invalid")
	}
	switch status.Phase {
	case "", PhasePrepareFront, PhaseDeployBackend, PhaseVerifyBackend, PhaseFinalizeFront, PhaseRollbackBackend, PhaseRollbackFront, PhaseComplete:
	default:
		return "", errors.New("catalog rollout phase is invalid")
	}
	// Slashes are absent from every validated field. '@' represents a reason colon;
	// it is absent from the reason alphabet and allowed by Coolify descriptions.
	description := PublishedStatusPrefix + strings.Join([]string{
		strconv.FormatUint(status.Revision, 10), status.Request.RequestID,
		string(status.State), string(status.Phase), status.DeploymentID,
		strings.ReplaceAll(status.Reason, ":", "@"), strconv.FormatInt(status.UpdatedAt.UTC().Unix(), 10),
	}, "/")
	if len(description) > maxPublishedStatusLength {
		return "", fmt.Errorf("published catalog rollout status exceeds %d bytes", maxPublishedStatusLength)
	}
	return description, nil
}

func DecodePublishedStatus(description string) (Status, bool, error) {
	description = strings.TrimSpace(description)
	if strings.HasPrefix(description, PublishedStatusPrefix) {
		status, err := decodeDelimitedPublishedStatus(description)
		return status, true, err
	}
	if strings.HasPrefix(description, "mcp-cr-") {
		return Status{}, true, errors.New("unsupported catalog status encoding")
	}
	if !strings.HasPrefix(description, legacyPublishedStatusPrefix) {
		return Status{}, false, nil
	}
	if len(description) > maxPublishedStatusLength {
		return Status{}, true, errors.New("published catalog rollout status is too large")
	}
	decoder := json.NewDecoder(strings.NewReader(strings.TrimPrefix(description, legacyPublishedStatusPrefix)))
	decoder.DisallowUnknownFields()
	var envelope compactStatus
	if err := decoder.Decode(&envelope); err != nil {
		return Status{}, true, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Status{}, true, errors.New("published catalog rollout status has trailing data")
	}
	if !requestPattern.MatchString(envelope.RequestID) || envelope.State == StateIdle || envelope.UpdatedAt <= 0 ||
		!publishedDeploymentPattern.MatchString(envelope.DeploymentID) || !publishedReasonPattern.MatchString(envelope.Reason) {
		return Status{}, true, errors.New("published catalog rollout status is invalid")
	}
	return Status{
		SchemaVersion: 1, Revision: envelope.Revision,
		Request: Request{RequestID: envelope.RequestID}, State: envelope.State,
		Phase: envelope.Phase, DeploymentID: envelope.DeploymentID,
		Reason: envelope.Reason, UpdatedAt: time.Unix(envelope.UpdatedAt, 0).UTC(),
	}, true, nil
}

func decodeDelimitedPublishedStatus(description string) (Status, error) {
	if len(description) > maxPublishedStatusLength {
		return Status{}, errors.New("published catalog rollout status is too large")
	}
	fields := strings.Split(strings.TrimPrefix(description, PublishedStatusPrefix), "/")
	if len(fields) != 7 {
		return Status{}, errors.New("published catalog rollout field count is invalid")
	}
	revision, revisionErr := strconv.ParseUint(fields[0], 10, 64)
	updated, updatedErr := strconv.ParseInt(fields[6], 10, 64)
	if revisionErr != nil || updatedErr != nil {
		return Status{}, errors.New("published catalog rollout number is invalid")
	}
	status := Status{
		SchemaVersion: 1, Revision: revision, Request: Request{RequestID: fields[1]},
		State: State(fields[2]), Phase: Phase(fields[3]), DeploymentID: fields[4],
		Reason: strings.ReplaceAll(fields[5], "@", ":"), UpdatedAt: time.Unix(updated, 0).UTC(),
	}
	canonical, err := EncodePublishedStatus(status)
	if err != nil || canonical != description {
		return Status{}, errors.New("published catalog rollout encoding is invalid")
	}
	return status, nil
}
