// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	apiutils "github.com/ironcore-dev/provider-utils/apiutils/api"
	"github.com/ironcore-dev/provider-utils/storeutils/store"
)

// fakeStore is an in-memory implementation of store.Store mimicking the omap
// store semantics relevant for the migration: create refuses existing objects,
// create/update set CreatedAt and increment the ResourceVersion and update
// fails on a stale ResourceVersion. Objects are deep copied so callers never
// share memory with the store.
type fakeStore[E apiutils.Object] struct {
	mu      sync.Mutex
	objects map[string]E
}

func newFakeStore[E apiutils.Object]() *fakeStore[E] {
	return &fakeStore[E]{objects: map[string]E{}}
}

func fakeClone[E apiutils.Object](obj E) E {
	data, err := json.Marshal(obj)
	if err != nil {
		panic(fmt.Sprintf("failed to marshal object: %v", err))
	}
	cloned := reflect.New(reflect.TypeOf(obj).Elem()).Interface()
	if err := json.Unmarshal(data, cloned); err != nil {
		panic(fmt.Sprintf("failed to unmarshal object: %v", err))
	}
	clone, ok := cloned.(E)
	if !ok {
		panic(fmt.Sprintf("failed to convert %T to store object type", cloned))
	}
	return clone
}

func (f *fakeStore[E]) Create(_ context.Context, obj E) (E, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.objects[obj.GetID()]; ok {
		var zero E
		return zero, fmt.Errorf("object with id %q %w", obj.GetID(), store.ErrAlreadyExists)
	}

	obj = fakeClone(obj)
	obj.SetCreatedAt(time.Now())
	obj.IncrementResourceVersion()
	f.objects[obj.GetID()] = fakeClone(obj)
	return obj, nil
}

func (f *fakeStore[E]) Get(_ context.Context, id string) (E, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	obj, ok := f.objects[id]
	if !ok {
		var zero E
		return zero, fmt.Errorf("unable to get object %q: %w", id, store.ErrNotFound)
	}
	return fakeClone(obj), nil
}

func (f *fakeStore[E]) Update(_ context.Context, obj E) (E, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	oldObj, ok := f.objects[obj.GetID()]
	if !ok {
		var zero E
		return zero, fmt.Errorf("unable to get object %q: %w", obj.GetID(), store.ErrNotFound)
	}

	// Mimic the omap store: objects that are deleted and have no finalizers
	// left are removed from the store.
	if obj.GetDeletedAt() != nil && len(obj.GetFinalizers()) == 0 {
		delete(f.objects, obj.GetID())
		return fakeClone(obj), nil
	}

	if oldObj.GetResourceVersion() != obj.GetResourceVersion() {
		var zero E
		return zero, fmt.Errorf("failed to update object %q: %w", obj.GetID(), store.ErrResourceVersionNotLatest)
	}

	obj = fakeClone(obj)
	obj.IncrementResourceVersion()
	f.objects[obj.GetID()] = fakeClone(obj)
	return obj, nil
}

func (f *fakeStore[E]) Delete(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	obj, ok := f.objects[id]
	if !ok {
		return fmt.Errorf("unable to get object %q: %w", id, store.ErrNotFound)
	}

	if len(obj.GetFinalizers()) == 0 {
		delete(f.objects, id)
		return nil
	}

	if obj.GetDeletedAt() != nil {
		return nil
	}

	obj = fakeClone(obj)
	now := time.Now()
	obj.SetDeletedAt(&now)
	obj.IncrementResourceVersion()
	f.objects[id] = fakeClone(obj)
	return nil
}

func (f *fakeStore[E]) List(_ context.Context, _ ...store.ListOption) ([]E, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	objects := make([]E, 0, len(f.objects))
	for _, obj := range f.objects {
		objects = append(objects, fakeClone(obj))
	}
	return objects, nil
}

func (f *fakeStore[E]) Watch(_ context.Context, _ ...store.ListOption) (store.Watch[E], error) {
	return nil, fmt.Errorf("watch is not implemented by fakeStore")
}
