// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// AnnotationLastAuthor is set on a resource to who last changed it through the
// panel, as presented to the cluster. Changes made elsewhere leave it as it is.
const AnnotationLastAuthor = "varcogateway.dev/last-author"

// ErrNotRecorded reports a write refused because it is not recorded in the
// history. Nothing has been sent to the cluster.
var ErrNotRecorded = errors.New("write not recorded in the history")

// Client is how the panel reaches the cluster: it reads freely and writes only
// within a recorded change, taken from the context, marking what it writes with
// the author. It offers no other way to write.
type Client struct {
	client.Reader
	writer client.Writer
}

// NewClient builds the client of the panel on a client of the cluster.
func NewClient(c client.Client) *Client {
	return &Client{Reader: c, writer: c}
}

// Create creates a resource. Creating a key gives its name to the history entry
// still waiting for it, so keys cannot leave the name to the cluster.
func (c *Client) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	var newKey *string
	if key, ok := obj.(*v1alpha1.Key); ok {
		newKey = &key.Name
	}
	change, err := prepare(ctx, newKey)
	if err != nil {
		return err
	}
	annotate(obj, change.Actor())
	return c.writer.Create(ctx, obj, opts...)
}

// Update replaces a resource.
func (c *Client) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	change, err := prepare(ctx, nil)
	if err != nil {
		return err
	}
	annotate(obj, change.Actor())
	return c.writer.Update(ctx, obj, opts...)
}

// Delete marks a resource with who deletes it, which shows for as long as
// finalizers keep it, then deletes it. The mark changes the resource version, so
// a precondition on it cannot hold.
func (c *Client) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	change, err := prepare(ctx, nil)
	if err != nil {
		return err
	}
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{AnnotationLastAuthor: change.Actor()},
	}})
	if err != nil {
		return fmt.Errorf("encode the author: %w", err)
	}
	// A copy: the answer of the patch must not replace what the caller holds.
	marked, ok := obj.DeepCopyObject().(client.Object)
	if !ok {
		return fmt.Errorf("%T is not a resource", obj)
	}
	if err := c.writer.Patch(ctx, marked, client.RawPatch(types.MergePatchType, patch)); err != nil {
		return fmt.Errorf("mark the author: %w", err)
	}
	return c.writer.Delete(ctx, obj, opts...)
}

// prepare returns the change a write belongs to.
func prepare(ctx context.Context, newKey *string) (*Change, error) {
	change, ok := FromContext(ctx)
	if !ok {
		return nil, fmt.Errorf("%w: no change in the context", ErrNotRecorded)
	}
	if err := change.prepareWrite(ctx, newKey); err != nil {
		return nil, err
	}
	return change, nil
}

func annotate(obj client.Object, author string) {
	// A copy: the map may be shared with another object.
	annotations := maps.Clone(obj.GetAnnotations())
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[AnnotationLastAuthor] = author
	obj.SetAnnotations(annotations)
}
