package cluster

import (
	"context"
	"encoding/json"
	"time"

	client "go.etcd.io/etcd/client/v3"
)

// Heartbeats are observations only. Keeping them off the registration key
// avoids invalidating a scheduling transaction whenever a node checks in.
type heartbeat struct {
	Term  uint64 `json:"term"`
	At    int64  `json:"at"`
	lease client.LeaseID
}

const (
	heartbeatInterval = 2 * time.Second
	heartbeatTimeout  = 4 * time.Second
)

// LastSeen returns the last observation for this registration, in Unix ms.
// A cold start can restore leased keys. Require evidence in the current
// control store Raft term, independent of the GDAC scheduler's election.
func (v View) LastSeen(id string) int64 {
	b := v.beats[id]
	if b.lease == 0 || b.lease != v.Active[id].lease || b.Term == 0 || b.Term != v.raftTerm {
		return 0
	}
	return b.At
}

func (v View) Confirmed(id string, now int64) bool {
	at := v.LastSeen(id)
	return at > 0 && at > now-heartbeatTimeout.Milliseconds() && at <= now+heartbeatInterval.Milliseconds()
}

func (v View) heartbeatDue(id string, now int64) bool {
	at := v.LastSeen(id)
	return at == 0 || at <= now-heartbeatInterval.Milliseconds() || at > now+heartbeatInterval.Milliseconds()
}

func (v View) heartbeatOp(id string, lease client.LeaseID, now int64) client.Op {
	data, _ := json.Marshal(heartbeat{Term: v.raftTerm, At: now})
	return client.OpPut(heartbeatPrefix+id, string(data), client.WithLease(lease))
}

// Heartbeat is for the voter's own session. Entry and Worker observations
// are included in the transaction that records their authenticated polls.
func (s *Session) Heartbeat(ctx context.Context, v View) error {
	id, lease := s.store.id, s.lease.Lease()
	if v.Active[id].lease != lease {
		return ErrNoSession
	}
	now := time.Now().UnixMilli()
	if !v.heartbeatDue(id, now) {
		return nil
	}
	r, err := s.store.kv.Txn(ctx).If(s.live()).Then(v.heartbeatOp(id, lease, now)).Commit()
	if err != nil {
		return err
	}
	if !r.Succeeded {
		return ErrNoSession
	}
	return nil
}
