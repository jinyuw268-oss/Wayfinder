package remote

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/remote/readpreview"
)

const snapshotEvidenceCapability = "snapshot.evidence"

// Advertise only the negotiated format. Do not make speculative object
// requests or add denial records during the handshake.
func advertiseSnapshotEvidence(caps []string, panel bool) []string {
	if len(caps) < 32 && slices.Contains(caps, "snapshot.details") && !slices.Contains(caps, snapshotEvidenceCapability) &&
		(slices.Contains(caps, string(readpreview.ListTerminals)) || panel && slices.Contains(caps, string(readpreview.Health))) {
		return append(caps, snapshotEvidenceCapability)
	}
	return caps
}

type rowEvidence struct {
	GlobalGuardHealthy *bool      `json:"globalGuardHealthy,omitempty"`
	ResidentGuard      *bool      `json:"residentGuard,omitempty"`
	PanelState         string     `json:"panelState,omitempty"`
	PanelCheckedAt     *time.Time `json:"panelCheckedAt,omitempty"`
}

type guardSample struct {
	at               time.Time
	global, resident bool
}

// Per-request observations. Only rows that survive the normal projection and
// the final authorization check can carry either pair of fields.
type snapshotEvidence struct {
	guards     map[string]guardSample
	panelState string
	panelAt    time.Time
}

func (e *snapshotEvidence) fetch(lab *isolatedRead, allowed func(string) bool) readpreview.Fetch {
	return func(ctx context.Context, action readpreview.Action, target string) (readpreview.SourceSnapshot, error) {
		obs := readpreview.CatalogObservers{Allowed: allowed}
		if action == readpreview.ListTerminals {
			e.guards = make(map[string]guardSample)
			obs.Guards = func(id string, at time.Time, global, resident bool) {
				e.guards[id] = guardSample{at, global, resident}
			}
		} else if action == readpreview.Health && lab.panelResponding != nil {
			obs.Health = func(ctx context.Context) {
				// A failed check says nothing about the kernel or the reason for failure.
				e.panelState = "unverified"
				if lab.panelResponding(ctx) {
					e.panelState = "responding"
				}
				e.panelAt = time.Now().UTC()
			}
		}
		return lab.source.FetchObserved(ctx, action, target, obs)
	}
}

func (e snapshotEvidence) row(action readpreview.Action, r readpreview.Row, at time.Time) rowEvidence {
	fresh := func(t time.Time) bool {
		return !t.IsZero() && !t.After(at) && !t.Before(at.Add(-2*time.Minute))
	}
	switch action {
	case readpreview.ListTerminals:
		sample, ok := e.guards[r.ID]
		if ok && r.State != "unknown" && fresh(sample.at) && r.LastChecked != nil && sample.at.Equal(*r.LastChecked) &&
			r.GuardOK != nil && *r.GuardOK == (sample.global && sample.resident) {
			return rowEvidence{GlobalGuardHealthy: &sample.global, ResidentGuard: &sample.resident}
		}
	case readpreview.Health:
		if (e.panelState == "responding" || e.panelState == "unverified") && fresh(e.panelAt) {
			return rowEvidence{PanelState: e.panelState, PanelCheckedAt: &e.panelAt}
		}
	}
	return rowEvidence{}
}
