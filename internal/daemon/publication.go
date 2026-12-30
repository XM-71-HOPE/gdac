package daemon

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/packages"
)

func (s *server) outputPath(job, path string) (string, error) {
	if !identity.ValidName(job) || !domain.OutputPath(path) {
		return "", errors.New("invalid job output directory")
	}
	return filepath.Join(s.executor.Backend.Root, "outputs", job, path), nil
}

type publicationScan struct {
	task   control.PublicationTask
	done   chan control.PublicationResult
	result *control.PublicationResult
}

// Scan off the heartbeat loop. Keep the observation until a committed
// snapshot acknowledges it. Losing a scan can never rerun a job command.
func (s *server) publicationTick(ctx context.Context, next *control.PublicationTask) *control.PublicationResult {
	if active := s.publishing; active != nil {
		if active.result == nil {
			select {
			case r := <-active.done:
				active.result = &r
			default:
				return nil
			}
		}
		if next != nil && *next == active.task && active.result.Task == active.task {
			return active.result
		}
		s.publishing = nil
	}
	if next == nil {
		return nil
	}
	scan := &publicationScan{task: *next, done: make(chan control.PublicationResult, 1)}
	s.publishing = scan
	go func() {
		r := control.PublicationResult{Task: scan.task}
		var m packages.Manifest
		path, err := s.outputPath(scan.task.Job, scan.task.Path)
		if err == nil {
			m, err = packages.Scan(path)
			if err == nil {
				r.Digest, r.Size, err = m.IdentifyForRegistration()
			}
			if err == nil {
				err = s.saveManifest(m, r.Digest)
			}
		}
		if err != nil {
			r.Error = safeStorageText(err.Error())
		}
		if s.worker != nil {
			// Sending a large manifest on the heartbeat would block evidence
			// and exceed the normal size limit. The next poll acknowledges
			// the committed result, including a lost response to this call.
			if r.Error != "" {
				m = nil
			}
			send, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			if err := s.worker.Call(send, "", "/v1/worker/publication", manifestReport{r, m}, new(bool)); err != nil {
				log.Printf("publication %s: %v", r.Task.Ref, err)
				r = control.PublicationResult{}
			}
		}
		scan.done <- r
	}()
	return nil
}

// Keep the full manifest off the replicated log. The voter checks its
// structure and recomputes both fields before accepting a worker result.
type manifestReport struct {
	Result   control.PublicationResult
	Manifest packages.Manifest
}

func (report manifestReport) checked() control.PublicationResult {
	r := report.Result
	if r.Error != "" {
		r.Error = safeStorageText(r.Error)
		if r.Error == "" {
			r.Error = "publication failed"
		}
		return r
	}
	digest, size, err := report.Manifest.IdentifyForRegistration()
	if errors.Is(err, packages.ErrManifestTooLarge) {
		r.Error = err.Error()
	} else if report.Manifest == nil || err != nil || digest != r.Digest || size != r.Size {
		r.Error = "invalid publication manifest, digest or byte count"
	}
	return r
}

func (s *server) receivePublication(w http.ResponseWriter, r *http.Request, node string) {
	var report manifestReport
	if !readLimitedJSON(w, r, &report, packages.MaxManifestBytes+(256<<10)) {
		return
	}
	result := report.checked()
	err := s.recordFor(r.Context(), node, func(st *control.State, f control.Fleet) error {
		st.ObservePublication(node, result)
		return nil
	})
	if err != nil {
		writeAPIError(w, err, 503)
		return
	}
	respond(w, true)
}
