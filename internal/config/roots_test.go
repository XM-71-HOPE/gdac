package config

import (
	"os"
	"testing"

	"gdac/internal/local"
)

func TestRootsMigrationAndBoundaries(t *testing.T) {
	dir := t.TempDir() + "/deployment/nodes/node"
	if err := os.MkdirAll(dir+"/inbox", 0700); err != nil {
		t.Fatal(err)
	}
	legacy := []string{"/dataset", dir, dir + "/api", "/", "/dataset"}
	roots, err := ReadRoots(dir, legacy)
	if err != nil || len(roots) != 2 || !roots.Allows("/dataset/train") || !roots.Allows(dir+"/inbox") || roots.Allows("/dataset-2") || roots.Allows(dir+"/inboxXXX") || roots.Allows(dir+"/inbox/../api") || ValidRoot(dir, dir+"/inbox/sub") {
		t.Fatal(roots, err)
	}
	lock, err := LockRoots(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if l, err := LockRoots(dir, false); err == nil {
		l.Close()
		t.Fatal("concurrent reader")
	}
	path := dir + "/" + RootsFile
	if err := local.Write(path, PackageRoots{}); err != nil {
		t.Fatal(err)
	}
	if roots, err := ReadRoots(dir, legacy); err != nil || roots == nil || len(roots) != 0 {
		t.Fatal(roots, err)
	}
	if err := local.Write(path, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRoots(dir, legacy); err == nil {
		t.Fatal("null ACL restored legacy access")
	}
}
