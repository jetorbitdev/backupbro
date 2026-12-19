package runner

import (
	"testing"

	"backupbro/engine/internal/restic"
)

func TestSnapshotRoot(t *testing.T) {
	tagged := restic.Snapshot{Tags: []string{"bb", "bb-kind:files", "bb-root:/host"}}
	if got := SnapshotRoot(tagged, "/elsewhere"); got != "/host" {
		t.Fatalf("tagged: got %q", got)
	}
	if got := SnapshotRoot(restic.Snapshot{Tags: []string{"bb"}}, "/host"); got != "/host" {
		t.Fatalf("fallback: got %q", got)
	}
}
