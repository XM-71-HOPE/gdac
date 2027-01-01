//go:build !gdac_landlock_lab

package runtime

// A regular build must never dispatch an unvalidated isolation backend.
const unixCandidate = false
