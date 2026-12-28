package cluster

import (
	"testing"
	"time"
)

func TestHeartbeatEvidence(t *testing.T) {
	const now = int64(100_000)
	v := View{Active: map[string]Presence{"node": {lease: 5}}, raftTerm: 2, beats: map[string]heartbeat{}}
	for _, tc := range []struct {
		name           string
		b              heartbeat
		confirmed, due bool
	}{
		{"registration only", heartbeat{}, false, true},
		{"new session", heartbeat{2, now, 4}, false, true},
		{"old raft term", heartbeat{1, now, 5}, false, true},
		{"recent", heartbeat{2, now - 1, 5}, true, false},
		{"renew", heartbeat{2, now - heartbeatInterval.Milliseconds(), 5}, true, true},
		{"timed out", heartbeat{2, now - heartbeatTimeout.Milliseconds(), 5}, false, true},
		{"clock skew", heartbeat{2, now + time.Minute.Milliseconds(), 5}, false, true},
	} {
		v.beats["node"] = tc.b
		if v.Confirmed("node", now) != tc.confirmed || v.heartbeatDue("node", now) != tc.due {
			t.Errorf("wrong freshness for %s", tc.name)
		}
	}
}
