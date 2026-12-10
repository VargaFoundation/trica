package docscheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skippedDirs are not part of the repository's tracked tree.
var skippedDirs = map[string]bool{".git": true, "node_modules": true, "dist": true, ".cache": true}

// TestNoSymlinkLeavesTheRepository guards the repository as an Argo CD Helm source: Argo CD
// refuses a repository holding a link that is absolute or resolves outside it ("repository
// contains out-of-bounds symlinks"), which blocks the deployment of charts/trica. Fixtures
// that need links (internal/agent/testdata) list them in a manifest and recreate them at test time.
func TestNoSymlinkLeavesTheRepository(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if bad := outOfBoundsSymlinks(t, root); len(bad) > 0 {
		t.Fatalf("symbolic links absolute or leaving the repository (Argo CD refuses the repo):\n  %s",
			strings.Join(bad, "\n  "))
	}
}

// TestSymlinkGuardRejects proves the check fails on the defects it exists for.
func TestSymlinkGuardRejects(t *testing.T) {
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "a", "b"), 0o755))
	must(os.WriteFile(filepath.Join(root, "f"), nil, 0o644))
	must(os.Symlink("../f", filepath.Join(root, "a", "ok"))) // inside: allowed
	if bad := outOfBoundsSymlinks(t, root); len(bad) != 0 {
		t.Fatalf("an in-bounds relative link was rejected: %v", bad)
	}
	must(os.Symlink("/lib/systemd/system/x.service", filepath.Join(root, "abs")))
	must(os.Symlink("../../../outside", filepath.Join(root, "a", "b", "up")))
	must(os.Symlink("socket:[1]", filepath.Join(root, "a", "b", "sock"))) // resolves inside, dangling: allowed
	bad := outOfBoundsSymlinks(t, root)
	if len(bad) != 2 {
		t.Fatalf("want the absolute and the escaping link rejected, got %v", bad)
	}
}

// outOfBoundsSymlinks lists the links below root whose target is absolute or, resolved
// against the link's directory, leaves root.
func outOfBoundsSymlinks(t testing.TB, root string) []string {
	t.Helper()
	var bad []string
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if p != root && skippedDirs[e.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if e.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		target, err := os.Readlink(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if filepath.IsAbs(target) {
			bad = append(bad, rel+" -> "+target+" (absolute)")
			return nil
		}
		r, err := filepath.Rel(root, filepath.Join(filepath.Dir(p), target))
		if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			bad = append(bad, rel+" -> "+target+" (leaves the repository)")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return bad
}
