package runtime

import (
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/trustprep"
)

// ProductStrictWriteOptions belongs only to the privileged local bootstrap.
// Paths and the Access audience/issuer must come from explicit owner
// provisioning, never from a mobile request or an unprivileged broker.
type ProductStrictWriteOptions struct {
	Explicit       bool
	Hub            *ports.Hub
	Trust          *trustprep.Store
	RouterID       string
	AccessIssuer   string
	AccessAudience string
	ApprovalFile   string
	JournalDir     string
}
