package workflowpolicy

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestOfficialCIFixtureImagesUseImmutableRegistryReferences(t *testing.T) {
	for _, tc := range []struct {
		name, path, pattern, old string
	}{
		{"debian", "../../.github/workflows/p15-edge.yml", `docker\.io/library/debian@sha256:[a-f0-9]{64} sh -euxc`, "debian:bookworm-slim sh -euxc"},
		{"postgres", "../../.github/workflows/trusted-linux-workcell-e2e.yml", `P12_POSTGRES_IMAGE: public\.ecr\.aws/docker/library/postgres@sha256:18cfe3ef5e6815560c98237d6216d1e5119702fb0f3894c8785dd58b8bbe5d73`, "P12_POSTGRES_IMAGE: docker.io/"},
		{"alpine", "../edgeclient/trusted_linux_workcell_rootless_cycles_e2e_test.go", `FROM docker\.io/library/alpine@sha256:[a-f0-9]{64}\\nCOPY fixture`, "FROM docker.io/library/alpine:3.20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			if !regexp.MustCompile(tc.pattern).Match(body) {
				t.Error("fixture must use an immutable official registry reference")
			}
			if strings.Contains(string(body), tc.old) {
				t.Error("fixture still depends on the previous Docker Hub reference")
			}
		})
	}
}

func TestContainerBuildsUseOfficialRegistryWithoutChangingPinnedContent(t *testing.T) {
	paths := []string{
		"../../Dockerfile", "../../Dockerfile.site", "../../Dockerfile.front-door",
		"../../Dockerfile.front-door-coordinator", "../../Dockerfile.validation-runner",
		"../../Dockerfile.sandbox-runner", "../../test/opencode-e2e/Dockerfile",
	}
	pins := map[string]string{
		"node:22-alpine3.24":        "1314fb30ec37592d5845e5a160d522c0e680972aa534549940b8d73bde88481a",
		"node:24-bookworm-slim":     "873f586f3794f52281bd039bf02c048a0be08fde619338f9941bad1eb6b34530",
		"golang:1.26.11-alpine3.24": "ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab",
		"golang:1.26.11-bookworm":   "ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52",
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(body), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[0] != "FROM" || strings.HasPrefix(fields[1], "cgr.dev/") || fields[1] == "scratch" {
				continue
			}
			const prefix = "docker.io/library/"
			image := fields[1]
			if !strings.HasPrefix(image, prefix) {
				t.Errorf("%s: builder image must use the official upstream registry: %s", path, image)
				continue
			}
			name, digest, ok := strings.Cut(strings.TrimPrefix(image, prefix), "@sha256:")
			if !ok || pins[name] == "" || digest != pins[name] {
				t.Errorf("%s: registry reference changed reviewed image content: %s", path, image)
			}
		}
	}
}
