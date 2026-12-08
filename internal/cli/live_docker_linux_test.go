package cli

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestComposeExecArgs(t *testing.T) {
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("pseudo-terminal unavailable: %v", err)
	}
	defer terminal.Close()

	pipe, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	defer writer.Close()

	command := []string{"docker", "compose", "exec", "app", "bin/ci"}
	noTTY := []string{"docker", "compose", "exec", "-T", "app", "bin/ci"}
	dockerExec := []string{"docker", "exec", "app", "bin/ci"}
	for _, tt := range []struct {
		name  string
		stdin io.Reader
		args  []string
		want  []string
	}{
		{"terminal", terminal, command, []string{"docker", "compose", "exec", "--interactive=false", "app", "bin/ci"}},
		{"pipe", pipe, command, command},
		{"reader", strings.NewReader("input"), command, command},
		{"explicit no TTY", terminal, noTTY, noTTY},
		{"non-Compose exec", terminal, dockerExec, dockerExec},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := composeExecArgs(tt.args, tt.stdin); !slices.Equal(got, tt.want) {
				t.Fatalf("composeExecArgs = %q, want %q", got, tt.want)
			}
		})
	}
}
