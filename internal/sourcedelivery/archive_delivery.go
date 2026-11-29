package sourcedelivery

import "context"

type deliveryScopeID struct{}
type deliveryScope struct {
	context context.Context
	done    func()
	caller  Caller
	pod     string
}

func (s *deliveryScope) close() {
	if s.done != nil {
		s.done()
	}
}

// Registration precedes the run lookup as well as payload work. Reauthorization
// reuses only the exact physical caller; the callback lives through result writes.
func (s *Server) registerDelivery(ctx context.Context, caller Caller) error {
	scope, ok := ctx.Value(deliveryScopeID{}).(*deliveryScope)
	if !ok {
		return nil
	}
	var pod string
	if caller.Pod != nil {
		pod = string(caller.Pod.UID)
	}
	if scope.done != nil {
		if scope.caller != caller.owner() || scope.pod != pod {
			return &Failure{Code: "forbidden"}
		}
		return nil
	}
	registered, done, err := s.startDelivery(ctx, caller)
	if err != nil {
		return err
	}
	scope.context, scope.done, scope.caller, scope.pod = registered, done, caller.owner(), pod
	return nil
}

func deliveryContext(ctx context.Context) context.Context {
	if scope, ok := ctx.Value(deliveryScopeID{}).(*deliveryScope); ok && scope.context != nil {
		return scope.context
	}
	return ctx
}
