package install

import (
	"os"
	"strings"
	"testing"
)

func TestDockerAndInstallerUseSameDaemonTag(t *testing.T) {
	script, err := os.ReadFile("../../DockerInit.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `AMNEZIAWG_GO_REF="${AMNEZIAWG_GO_REF:-`+defaultGoRef+`}"`) {
		t.Fatalf("DockerInit.sh must use the same AmneziaWG-go default as the installer (%s)", defaultGoRef)
	}
}
