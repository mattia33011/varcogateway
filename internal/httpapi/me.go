// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"fmt"
	"slices"

	"github.com/mattia33011/varcogateway/internal/permissions"
)

// GetMe tells who is logged in and what they may do. It answers also to who
// lacks the minimum permissions.
func (o operations) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	who := admissionFrom(ctx).who
	access, err := o.permissions.Access(ctx, who)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errClusterUnavailable, err)
	}
	actions := make([]Action, len(access.Actions))
	for i, a := range access.Actions {
		actions[i] = Action(a)
	}
	// Whoever cannot enter is reported as a Developer too: the contract has no
	// third level, and canEnter says that there is nothing to see.
	level := Developer
	if access.Level == permissions.LevelOperator {
		level = Operator
	}
	var environments *[]Environment
	if len(o.environments) > 0 {
		environments = new(slices.Clone(o.environments))
	}
	var update *Update
	// Who only uses the APIs can do nothing about it.
	if newer := o.updates.Newer(); newer != nil && access.CanEnter && level == Operator {
		update = &Update{Version: newer.Version, Url: newer.URL}
	}
	return GetMe200JSONResponse{
		User: who.User,
		// A list also without groups.
		Groups:   append([]string{}, who.Groups...),
		CanEnter: access.CanEnter,
		Level:    level,
		Actions:  actions,

		KeyMaxLifetimeDays: optional(o.keyMaxLifetimeDays),
		Environments:       environments,
		Version:            o.version,
		Update:             update,
	}, nil
}
