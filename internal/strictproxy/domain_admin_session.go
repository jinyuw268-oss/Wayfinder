package strictproxy

import "context"

// DomainLocalHostSession is an already authenticated, live session owned by
// the trusted local host. Neither this adapter nor any display action creates
// authentication. The host must report its current exact binding and close
// this same Done channel when the session is revoked or ends.
type DomainLocalHostSession interface {
	ReadAuthenticatedDomainAdministrator(context.Context) (DomainLocalAdministratorBinding, error)
	Done() <-chan struct{}
}

type DomainLocalAdminSession struct {
	host     DomainLocalHostSession
	hostDone <-chan struct{}
	bound    DomainLocalAdministratorBinding
	life     context.Context
	cancel   context.CancelFunc
}

var _ DomainLocalAdministrator = (*DomainLocalAdminSession)(nil)

func localSessionDone(done <-chan struct{}) bool {
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func NewDomainLocalAdminSession(ctx context.Context, host DomainLocalHostSession) (*DomainLocalAdminSession, error) {
	if !domainContext(ctx) || nilLocalSource(host) {
		return nil, errDomainOwner
	}
	done := host.Done()
	if localSessionDone(done) {
		return nil, errDomainOwner
	}
	binding, err := host.ReadAuthenticatedDomainAdministrator(ctx)
	if err != nil || !validDomainAdministrator(binding) || !domainContext(ctx) || host.Done() != done || localSessionDone(done) {
		return nil, errDomainOwner
	}
	life, cancel := context.WithCancel(ctx)
	s := &DomainLocalAdminSession{host: host, hostDone: done, bound: binding, life: life, cancel: cancel}
	// Propagate host withdrawal to a currently open human review too. End the
	// watcher when the explicitly supplied host lifetime or this adapter ends.
	go func() {
		select {
		case <-done:
			cancel()
		case <-life.Done():
		}
	}()
	return s, nil
}
func (s *DomainLocalAdminSession) Context() context.Context {
	if s == nil {
		return nil
	}
	return s.life
}
func (s *DomainLocalAdminSession) Close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

func (s *DomainLocalAdminSession) CurrentDomainAdministrator(ctx context.Context) (DomainLocalAdministratorBinding, error) {
	var empty DomainLocalAdministratorBinding
	if s == nil || !domainContext(ctx) || !domainContext(s.life) {
		return empty, errDomainOwner
	}
	if nilLocalSource(s.host) || s.host.Done() != s.hostDone || localSessionDone(s.hostDone) {
		s.Close()
		return empty, errDomainOwner
	}
	b, err := s.host.ReadAuthenticatedDomainAdministrator(ctx)
	if !domainContext(ctx) {
		return empty, errDomainOwner
	}
	if err != nil || b != s.bound || !domainContext(s.life) || s.host.Done() != s.hostDone || localSessionDone(s.hostDone) {
		s.Close() // A different person, scope, session or uncertain source is not a renewal.
		return empty, errDomainOwner
	}
	return b, nil
}
