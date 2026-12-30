package strictproxy

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"
)

// domainFileFence stores only a requirement bit in a trusted private directory.
// It is deliberately not a configuration, review ledger, or recovery receipt.
type domainFileFence struct{ root *os.Root }

const domainFenceRecord = "domain-policy-review-required-v1\n"

func domainFenceName(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", errDomainOwner
	}
	return "policy-required-" + id, nil
}

// domainFenceFile is the narrow file contract used to test write, sync,
// close and readback failures without changing platform behavior.
type domainFenceFile interface {
	io.Reader
	io.Writer
	Stat() (fs.FileInfo, error)
	Sync() error
	Close() error
}

type domainFenceFiles struct {
	lstat  func(string) (fs.FileInfo, error)
	open   func(string, int) (domainFenceFile, error)
	parent func() error
}

func (f domainFileFence) files() domainFenceFiles {
	return domainFenceFiles{
		lstat: f.root.Lstat,
		open: func(name string, flag int) (domainFenceFile, error) {
			return f.root.OpenFile(name, flag, 0600)
		},
		parent: func() error { return syncDomainFenceParent(f.root) },
	}
}

func validDomainFenceInfo(info fs.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Size() == int64(len(domainFenceRecord))
}

func readDomainFence(file domainFenceFile, expected fs.FileInfo) error {
	before, err := file.Stat()
	if err != nil {
		return err
	}
	if !validDomainFenceInfo(before) || !os.SameFile(expected, before) {
		return errDomainOwner
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(len(domainFenceRecord)+1)))
	if err != nil {
		return err
	}
	if string(raw) != domainFenceRecord {
		return errDomainOwner
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if !validDomainFenceInfo(after) || !os.SameFile(before, after) || before.ModTime() != after.ModTime() {
		return errDomainOwner
	}
	return nil
}

func (f domainFenceFiles) checkRecord(name string, expected fs.FileInfo) error {
	// Check the directory entry (not merely the followed target) on both
	// sides of the read so a replacement or symlink is not accepted.
	checkEntry := func() error {
		info, err := f.lstat(name)
		if err != nil {
			return err
		}
		if !validDomainFenceInfo(info) || !os.SameFile(expected, info) {
			return errDomainOwner
		}
		return nil
	}
	if err := checkEntry(); err != nil {
		return err
	}
	file, err := f.open(name, os.O_RDONLY)
	if err != nil {
		return err
	}
	if err = errors.Join(readDomainFence(file, expected), file.Close()); err != nil {
		return err
	}
	return checkEntry()
}

func (f domainFileFence) required(id string) (bool, error) {
	name, err := domainFenceName(id)
	if err != nil || f.root == nil {
		return false, errDomainOwner
	}
	root, err := f.root.Stat(".")
	if err != nil || !root.IsDir() {
		return false, errDomainOwner
	}
	files := f.files()
	info, err := files.lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, files.checkRecord(name, info)
}

func (f domainFileFence) markRequired(id string) error {
	name, err := domainFenceName(id)
	if err != nil || f.root == nil {
		return errDomainOwner
	}
	return f.files().mark(name)
}

func (f domainFenceFiles) mark(name string) error {
	expected, err := f.lstat(name)
	create := errors.Is(err, fs.ErrNotExist)
	if err != nil && !create {
		return err
	}
	flags := os.O_RDWR // existing markers must be checked and synced, never truncated
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	} else if !validDomainFenceInfo(expected) {
		return errDomainOwner
	}
	file, err := f.open(name, flags)
	if err != nil {
		// Exclusive-create conflicts are a safe refusal; a later invocation
		// must validate and sync the visible file from scratch.
		return err
	}
	if create {
		expected, err = file.Stat()
		if err == nil && (expected == nil || !expected.Mode().IsRegular() || expected.Size() != 0) {
			err = errDomainOwner
		}
		if err == nil {
			var n int
			n, err = io.WriteString(file, domainFenceRecord)
			if err == nil && n != len(domainFenceRecord) {
				err = io.ErrShortWrite
			}
		}
	} else {
		err = readDomainFence(file, expected)
	}
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = f.checkRecord(name, expected); err != nil {
		return err
	}
	if err = f.parent(); err != nil {
		return err
	}
	// Check the actual name again after the platform commit barrier.
	return f.checkRecord(name, expected)
}

// domainFenceState separates an unchecked or unreadable identity from an
// affirmative absence. A stored requirement cannot recreate owner authority.
type domainFenceState uint8

const (
	domainFenceUnchecked domainFenceState = iota
	domainFenceAbsent
	domainFenceRequired
	domainFenceUnavailable
	domainFenceReading
)

// runFenceIO bounds the caller's wait. An unresponsive filesystem retains the
// one worker slot so repeated requests cannot grow blocked goroutines. No
// owner/manager lock may be held by the caller when invoking it.
func (o *domainOwner) runFenceIO(parent context.Context, run func() (bool, error)) (bool, error) {
	if !domainContext(parent) {
		return false, errDomainOwner
	}
	ctx, cancel := context.WithTimeout(parent, 250*time.Millisecond)
	defer cancel()
	select {
	case o.fenceSlot <- struct{}{}:
	default:
		return false, errDomainOwner
	}
	type result struct {
		required bool
		err      error
	}
	out := make(chan result, 1)
	go func() {
		required, err := run()
		<-o.fenceSlot
		out <- result{required, err}
	}()
	select {
	case r := <-out:
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return r.required, r.err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// primeDomainDevice is the trusted preparation phase. Only a fresh check for
// the very same ID can turn an unavailable result into verified absence.
// Selection in step consumes only this pinned, process-local result.
func (o *domainOwner) primeDomainDevice(ctx context.Context, id string) error {
	if o == nil || !idPattern.MatchString(id) || !domainContext(ctx) {
		return errDomainOwner
	}
	if o.fence == nil {
		return nil
	}
	o.mu.Lock()
	prior := o.fenceStates[id]
	if prior == domainFenceAbsent || prior == domainFenceRequired {
		o.mu.Unlock()
		return nil
	}
	if prior == domainFenceReading {
		o.mu.Unlock()
		return errDomainOwner
	}
	o.fenceStates[id] = domainFenceReading
	o.mu.Unlock()
	required, err := o.runFenceIO(ctx, func() (bool, error) { return o.fence.required(id) })
	o.mu.Lock()
	defer o.mu.Unlock()
	if state := o.fenceStates[id]; state == domainFenceRequired || state == domainFenceAbsent {
		return err
	}
	switch {
	case required:
		o.fenceStates[id] = domainFenceRequired
	case err != nil:
		o.fenceStates[id] = domainFenceUnavailable
	default:
		o.fenceStates[id] = domainFenceAbsent
	}
	return err
}

// domainUnboundFence is non-I/O and only applies when no exact selection was
// returned. The owner's ordinary sticky requirement still applies to a bound
// identity that has lost its reservation.
func (o *domainOwner) domainUnboundFence(id string) domainFenceState {
	if o == nil {
		return domainFenceUnavailable
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fence == nil || o.devices[id] != nil {
		return domainFenceAbsent
	}
	return o.fenceStates[id]
}
