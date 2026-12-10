package deploy

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupHelp(t *testing.T) {
	if err := Setup([]string{"--help"}); err != nil {
		t.Fatal(err)
	}
	if err := Setup([]string{"--force"}); err == nil {
		t.Fatal("unexpectedly accepted unsupported option")
	}
}

func TestPreflight(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "var", "vmail"), 0755); err != nil {
		t.Fatal(err)
	}
	// Only use a fixture filesystem and simulated account/listener inventories.
	probe := `
set -eu
mkdir -p etc/nginx etc/letsencrypt
getent() { return 2; }
ss() { if [[ $2 =~ :(25|80|443)$ ]]; then echo LISTEN; fi; }
conflicts .
valid_host mail.example.org
for invalid in localhost .example.org bad..example.org bad-.example.org 'a;whoami.example.org'; do
    if valid_host "$invalid"; then exit 7; fi
done
ss() { return 1; }
if conflicts . >/dev/null; then exit 8; fi
`
	cmd := exec.Command(bash, "-c", strings.ReplaceAll(preflight, "\r\n", "\n")+probe)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "/var/vmail\nport 25 is in use" {
		t.Fatalf("preflight: %v, %s", err, out)
	}
}
