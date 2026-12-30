package strictchecks

import "time"

// FieldLease is sampled while a real runtime pins its single-egress device.
// A nonzero generation identifies an admission, not an editable report tag.
type FieldLease struct {
	Device, Node                 string
	Config, Instance, Generation uint64
	Until                        time.Time
}
