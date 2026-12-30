// Package domainreview manages local candidate rules. It never attaches a resolver.
package domainreview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

const maxLedgerBytes = 256 << 10
const maxRevisions = 4096

var errLedger = errors.New("invalid local rule ledger; no changes made")
var errConflict = errors.New("rule revision changed; reopen and review")

type ledger struct {
	dir   *os.Root
	scope dp.LocalScope
}

func (l ledger) prefix() string         { return fmt.Sprintf("domain-review-%x-", l.scope) }
func (l ledger) name(rev uint64) string { return fmt.Sprintf("%s%020d.json", l.prefix(), rev) }

// Verify every revision and its prior-version link. A torn/newer/malformed file
// is not a reason to return an older snapshot or invent an empty list.
func (l ledger) load() (dp.LocalCheckpoint, error) {
	base, err := dp.NewLocalCheckpoint(l.scope)
	if err != nil {
		return base, err
	}
	entries, err := fs.ReadDir(l.dir.FS(), ".")
	if err != nil {
		return base, err
	}
	var count uint64
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), l.prefix()) {
			continue
		}
		count++
		if count > maxRevisions || e.Name() != l.name(count) || !e.Type().IsRegular() {
			return base, errLedger
		}
		file, err := l.dir.Open(e.Name())
		if err != nil {
			return base, err
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxLedgerBytes+1))
		cerr := file.Close()
		if err != nil || cerr != nil || len(raw) > maxLedgerBytes {
			return base, errLedger
		}
		var n dp.LocalCheckpoint
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err = dec.Decode(&n); err != nil {
			return base, errLedger
		}
		// Our own encoding is canonical: reject trailing bytes, duplicate keys and
		// noncanonical rewrites rather than trusting ambiguous disk content.
		back, err := json.Marshal(n)
		if err != nil || !bytes.Equal(raw, back) {
			return base, errLedger
		}
		if _, err = n.Anchor(); err != nil || n.Scope != l.scope || n.Revision != count || n.Previous == nil || n.Previous.Version != base.Current.Version {
			return base, errLedger
		}
		base = n
	}
	return base, nil
}

func (l ledger) append(base, candidate dp.LocalCheckpoint) error {
	if base.Revision >= maxRevisions || candidate.Revision != base.Revision+1 || candidate.Scope != l.scope || candidate.Previous == nil || candidate.Previous.Version != base.Current.Version {
		return errLedger
	}
	if _, err := candidate.Anchor(); err != nil {
		return errLedger
	}
	raw, err := json.Marshal(candidate)
	if err != nil || len(raw) > maxLedgerBytes {
		return errLedger
	}
	// An exclusive new revision is our CAS. A collision is never overwritten,
	// and a partial append after a crash stays visible as an invalid ledger.
	f, err := l.dir.OpenFile(l.name(candidate.Revision), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		return errConflict
	}
	if err != nil {
		return err
	}
	n, werr := f.Write(raw)
	if werr == nil && n != len(raw) {
		werr = io.ErrShortWrite
	}
	if werr == nil {
		werr = f.Sync()
	}
	ce := f.Close()
	if werr != nil {
		return werr
	}
	if ce != nil {
		return ce
	}
	// Sync the directory entry on Linux before acknowledging the new revision.
	if err = syncLedgerDir(l.dir); err != nil {
		return err
	}
	found, err := l.load()
	if err != nil {
		return err
	}
	if found.Revision != candidate.Revision || found.Current.Version != candidate.Current.Version {
		return errors.New("local revision result unconfirmed; inspect ledger")
	}
	return nil
}

func showVersion(v string) string {
	if v == "" {
		return "off"
	}
	return v
}
func versionID(c dp.LocalCheckpoint) string {
	return strconv.FormatUint(c.Revision, 10) + ":" + showVersion(c.Current.Version)
}
