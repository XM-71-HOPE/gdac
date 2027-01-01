//go:build gdac_landlock_lab && gdac_landlock_gpu

package integration

import (
	"os"
	"testing"
)

// Historical two-tag comparison. Never select it for ordinary binaries.
func TestUnixPhysicalWorkerLab(t *testing.T) {
	if os.Getenv("GDAC_UNIX_LAB") != "1" || os.Getenv("GDAC_UNIX_GPU_LAB") != "1" {
		t.Skip("requires explicit disposable physical GPU lab")
	}
	testPhysicalWorker(t, "")
}
