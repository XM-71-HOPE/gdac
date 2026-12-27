package cluster

// Access belongs to a device's client. A node's service certificate and
// election status never imply client privileges.
type Access string

const (
	None     Access = "none"
	Viewer   Access = "viewer"
	Operator Access = "operator"
	Admin    Access = "admin"
)

func (a Access) rank() int {
	switch a {
	case None:
		return 0
	case Viewer:
		return 1
	case Operator:
		return 2
	case Admin:
		return 3
	}
	return -1
}

func (a Access) Valid() bool { return a.rank() >= 0 }

func (n Network) Allows(id string, minimum Access) bool {
	p, ok := n.Nodes[id]
	return ok && p.Phase == Active && minimum.Valid() && p.Access.rank() >= minimum.rank()
}
