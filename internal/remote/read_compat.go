package remote

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"wayfinder/internal/remote/readpreview"
)

// The prototype previously used "target". Keep the verified offline APKs
// usable, while all new clients use the documented V2.0 targetId. A request
// carrying both or additional fields is not allowed to choose precedence.
func (r *readRequest) UnmarshalJSON(raw []byte) error {
	type exact struct {
		RequestID string  `json:"requestId"`
		Action    string  `json:"action"`
		Target    *string `json:"targetId"`
		OldTarget *string `json:"target"`
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	_, hasCurrent := fields["targetId"]
	_, hasOld := fields["target"]
	if hasCurrent == hasOld {
		return errFrame
	}
	var in exact
	if err := json.Unmarshal(raw, &in, json.RejectUnknownMembers(true)); err != nil {
		return err
	}
	if (in.Target == nil) == (in.OldTarget == nil) {
		return errFrame
	}
	target := in.Target
	if target == nil {
		target = in.OldTarget
	}
	if !ident.MatchString(*target) {
		return errFrame
	}
	r.RequestID, r.Action, r.Target = in.RequestID, readpreview.Action(in.Action), *target
	return nil
}
