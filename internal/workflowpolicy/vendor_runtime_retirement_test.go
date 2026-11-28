package workflowpolicy

import (
	"os"
	"strings"
	"testing"
)

func TestVendorRuntimeRetiresExpiredBackport(t *testing.T) {
	for _, name := range []string{"Dockerfile", "Dockerfile.site", "Dockerfile.front-door", "Dockerfile.front-door-coordinator", "Dockerfile.validation-runner", "Dockerfile.sandbox-workcell"} {
		t.Run(name, func(t *testing.T) {
			body, err := os.ReadFile("../../" + name)
			if err != nil {
				t.Fatal(err)
			}
			text := string(body)
			for _, pkg := range []string{"glibc-2.44", "glibc-2.44-locale-posix", "ld-linux-2.44", "libcrypt1-2.44"} {
				if !strings.Contains(text, pkg+"=2.44-r30") {
					t.Errorf("missing reviewed vendor package %s=2.44-r30", pkg)
				}
			}
			for _, obsolete := range []string{"AS glibc-backport", "COPY --from=glibc-backport", "build-glibc-backport.sh"} {
				if strings.Contains(text, obsolete) {
					t.Errorf("runtime still assembles the retired backport: %s", obsolete)
				}
			}
		})
	}
}

func TestNewImageGatesDoNotConsumeTemporaryRuntimeProofs(t *testing.T) {
	for _, name := range []string{"security.yml", "sandbox-image-release.yml", "security-risk-watch.yml"} {
		body, err := os.ReadFile("../../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, obsolete := range []string{"--runtime-policy", "--runtime-proof", "prove-runtime-remediation.sh", "sandbox-workcell-zlib.openvex.json"} {
			if strings.Contains(string(body), obsolete) {
				t.Errorf("%s still qualifies findings using retired evidence: %s", name, obsolete)
			}
		}
	}
}

func TestDevelopmentRunnerUsesCorrectedGo(t *testing.T) {
	body, err := os.ReadFile("../../.github/workflows/development-runner.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"go-version: '1.26.11'", "go version go1.26.11 linux/amd64"} {
		if !strings.Contains(string(body), required) {
			t.Errorf("isolated runner must use and verify the corrected compiler: %s", required)
		}
	}
}

func TestImageGatesResolveConfigIdentityAcrossDockerStores(t *testing.T) {
	for _, name := range []string{"security.yml", "sandbox-image-release.yml", "security-risk-watch.yml"} {
		body, err := os.ReadFile("../../.github/workflows/" + name)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range []string{"docker image save --platform linux/amd64", "python3 scripts/docker-image-config-id.py", ".source.target.imageID == $id"} {
			if !strings.Contains(string(body), required) {
				t.Errorf("%s lost exact saved-image config binding %q", name, required)
			}
		}
	}
}
