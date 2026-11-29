package main

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/sourcedelivery"
)

type sourceDeliveryIdentity struct{}

func (o *serverOwners) beginSourceDelivery(ctx context.Context, caller sourcedelivery.Caller) (context.Context, func(), error) {
	phase, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	identity, err := o.deliveryIdentity(phase, caller)
	if err != nil {
		return ctx, nil, err
	}
	done, err := o.c.logs.BeginDelivery(phase, identity.RunID)

	return context.WithValue(ctx, sourceDeliveryIdentity{}, identity), done, err
}
