package control

import "gdac/internal/packages"

// StorageOperation is a voter-issued grant keyed by target. Only the addressed
// session sees it. The worker supplies observations, never a path or version.
type StorageOperation struct {
	After                                string `json:",omitempty"`
	OutputJob                            string `json:",omitempty"`
	ID, Session, Kind, Ref, Path, Digest string
	Apply                                bool
	CompletedAt                          int64
	Result                               *StorageReport
}

type StorageReport struct {
	ErrorCode                  string             `json:"error_code,omitempty"`
	Next                       string             `json:",omitempty"`
	Integrity                  packages.Integrity `json:",omitempty"`
	ID, Digest, Error, Invalid string
	Size                       int64
	Rows                       []Cleanup
}

type Cleanup struct {
	Integrity packages.Integrity `json:"integrity,omitempty"`
	Forgotten bool               `json:"forgotten,omitempty"`
	Ref       string             `json:"ref"`
	Reason    string             `json:"reason"`
	Bytes     int64              `json:"bytes"`
}
