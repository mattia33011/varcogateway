// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"

	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/live"
)

// tellChanges tells the hub of what changes in the resources of Varco, whoever
// changes it. It uses the watches of the controller: a hub costs none.
func tellChanges(ctx context.Context, watched cache.Cache, hub *live.Hub) error {
	if hub == nil {
		return nil
	}
	for kind, object := range map[live.Kind]client.Object{
		live.APIs: &v1alpha1.Api{}, live.Consumers: &v1alpha1.Consumer{},
		live.Keys: &v1alpha1.Key{}, live.Requests: &v1alpha1.AccessRequest{},
	} {
		informer, err := watched.GetInformer(ctx, object, cache.BlockUntilSynced(false))
		if err != nil {
			return fmt.Errorf("watch the %s for the panel: %w", kind, err)
		}
		changed := func(any) { hub.Changed(kind) }
		if _, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
			AddFunc: changed, DeleteFunc: changed,
			UpdateFunc: func(before, after any) {
				was, _ := before.(client.Object)
				is, _ := after.(client.Object)
				// The cache repeats now and then what it holds.
				if was == nil || is == nil || was.GetResourceVersion() != is.GetResourceVersion() {
					hub.Changed(kind)
				}
			},
		}); err != nil {
			return fmt.Errorf("watch the %s for the panel: %w", kind, err)
		}
	}
	return nil
}
