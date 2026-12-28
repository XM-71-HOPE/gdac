package control

// StorageOperation is a voter-issued grant keyed by target. Only the addressed
// session sees it. The worker supplies observations, never a path or version.
type StorageOperation struct {
	ID, Session, Kind, Ref, Path, Digest string
	Apply                                bool
	CompletedAt                          int64
	Result                               *StorageReport
}

type StorageReport struct {
	ID, Digest, Error, Invalid string
	Size                       int64
	Rows                       []Cleanup
}

type Cleanup struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"`
	Bytes  int64  `json:"bytes"`
}
