/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
 * Forbury Square, Reading, Berkshire, United Kingdom RG1 3EU.
 *
 * This Original Work is licensed under the European Union Public Licence
 * (EUPL) v.1.2 and is subject to its terms as set out below.
 *
 * If a copy of the EUPL was not distributed with this file, You can obtain
 * one at https://opensource.org/licenses/EUPL-1.2.
 *
 * The 'Compatible Licences' set out in the Appendix to the EUPL (as may be
 * amended by the European Commission) shall be deemed incompatible for
 * the purposes of the Work and the provisions of the compatibility
 * clause in Article 5 of the EUPL shall not apply.
 *
 * If using the Work as, or as part of, a network application, by
 * including the attribution notice(s) required under Article 5 of the EUPL
 * in the end user terms of the application under an appropriate heading,
 * such notice(s) shall fulfill the requirements of that article.
 * ********************************************************************* */

package core

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core/typedmap"
)

// ElementData is a container, within Flow Data, for the Property values relating
// to a particular Flow Element. Values are set by the Element during processing
// and retrieved using the string key of the Property.
//
// An instance is written only by the Flow Element that provides it, or by
// the Flow Elements that share its key, and only while they process. A write
// to Element Data built on BaseElementData once they have finished still goes
// ahead, apart from a write to an instance a cache shares, which is ignored,
// and logs a warning once for each place in the code that makes it. Element
// Data that embeds a WriteGuard refuses a late write with a panic when it
// calls CheckWrite, and lets it go ahead with a warning when it calls
// WarnLateWrite. An instance is not safe for writing from several
// goroutines at once, nor for reading while it is being written. Once its
// Flow Element has finished, the instance may be read from several
// goroutines at once, as the members of a parallel group read it, so an
// implementation must allow that.
//
// The exception is Element Data that reads its values from native results,
// such as the Device Detection DeviceData and the IP Intelligence Data. Such
// Element Data takes no lock and is not safe to use from several goroutines
// at once. Code that reads one instance from several goroutines, as the
// members of a parallel group after the Engine that adds it may, is
// responsible for thread-safe access, for example with a sync.Mutex the
// readers share. The Flow Elements in this repository take no such lock
// when they read other Element Data, so a lock the other readers share makes
// their reads safe only in a parallel group where none of these Flow
// Elements reads that instance.
//
// Element Data built on BaseElementData refuses reads once the Flow Data that
// holds it is closed. Get then returns an error that wraps
// ErrElementDataClosed, and AsMap panics with one. Its values go back to a
// pool for another request, so a reference kept after Close never reads them.
// Keeping a reference to Element Data after Close is not supported. Copy the
// values to keep first.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/conceptual-overview.md#element-data
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/features/resource-cleanup.md#reusing-element-data
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md#element-data
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/thread-safety.md?plain=1#L196-L221
type ElementData interface {
	// Get returns the value of a Property by its (case-insensitive) string name.
	// It returns an error if the Property is not present.
	Get(propertyName string) (any, error)
	// Set stores the value of a Property. A call once the Flow Elements that
	// write the instance have finished processing logs a warning, or panics
	// with ErrElementDataFinished where the Element Data calls CheckWrite.
	Set(propertyName string, value any)
	// AsMap returns all Property values keyed by normalized (lower-case) name.
	AsMap() map[string]any
}

// FlowDataAdded is implemented by Element Data that needs to know where it
// is held, such as Aspect Data, which explains a missing Property from the
// Engine that populates it. A Flow Data calls it when it stores the Element
// Data.
type FlowDataAdded interface {
	// AddedToFlowData is given the Flow Data, the key the Element Data is
	// stored under, and the Element Data as stored, which is the type that
	// embeds the implementation.
	AddedToFlowData(fd FlowData, key string, data ElementData)
}

// WriteGuard records whether the Flow Elements that write an Element Data
// have finished processing. The Pipeline marks it when they finish, and opens
// it again when a Flow Element sharing the key starts. Element Data that does
// not embed BaseElementData embeds a WriteGuard and calls CheckWrite, or
// WarnLateWrite, at the start of each method that writes a value.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L141-L149
type WriteGuard struct {
	finished atomic.Bool
	// pipeline is the Pipeline whose logger a late write is logged to, set
	// when the writers finish.
	pipeline atomic.Pointer[pipeline]
}

// CheckWrite panics with ErrElementDataFinished, naming what was written,
// once the Flow Elements that write the Element Data have finished.
func (g *WriteGuard) CheckWrite(name string) {
	if g.finished.Load() {
		panic(fmt.Errorf("cannot set '%s': %w", name, ErrElementDataFinished))
	}
}

// WarnLateWrite logs a warning, naming what was written, when it is called
// once the Flow Elements that write the Element Data have finished, and lets
// the write go ahead. The warning is logged once for each place in the code
// that writes late, in each Pipeline. Element Data calls it in place of
// CheckWrite only where code may write it late and a value written late is
// safe to store while other goroutines read the Element Data, as it is in a
// map that takes a lock.
func (g *WriteGuard) WarnLateWrite(name string) {
	if g.finished.Load() {
		g.warnLate(lateSetMessage, name)
	}
}

// warnLate logs message for a late write of the Property name, the first
// time the place in the code that wrote it does so.
func (g *WriteGuard) warnLate(message, name string) {
	w := warnings(g.pipeline.Load())
	if place, first := w.first(message); first {
		w.log(message, place, "property", name)
	}
}

func (g *WriteGuard) finishWriting(p *pipeline) {
	g.pipeline.Store(p)
	g.finished.Store(true)
}

func (g *WriteGuard) openForWriting() { g.finished.Store(false) }

// writeGuarded is Element Data that holds a WriteGuard.
type writeGuarded interface {
	finishWriting(p *pipeline)
	openForWriting()
}

// guardOf gives the WriteGuard of d, looking through views that wrap other
// Element Data, or nil.
func guardOf(d ElementData) writeGuarded {
	for d != nil {
		if g, ok := d.(writeGuarded); ok {
			return g
		}
		u, ok := d.(ElementDataUnwrapper)
		if !ok {
			return nil
		}
		d = u.UnwrapElementData()
	}
	return nil
}

// BaseElementData is the default ElementData implementation that concrete
// Element Data types embed. It stores Property values in a typed map.
//
// Each instance belongs to one Flow Data. The map behind it comes from a pool
// and goes back to it when that Flow Data is closed. The instance is then
// closed for good, and a read through it gives ErrElementDataClosed rather
// than the values of the request that has the map now.
type BaseElementData struct {
	WriteGuard
	store *elementValues
	// closed is set when the map has gone back to the pool.
	closed atomic.Bool
	// shared is set when something beyond the Flow Data holds the instance,
	// as a cache does, so it never goes back to the pool.
	shared atomic.Bool
}

// elementValues is the part of BaseElementData that the pool keeps.
//
// A read or write through a BaseElementData holds mu for reading and checks
// closed while it holds it. Release sets closed, then takes mu for writing
// to empty the map. So a read that started before release finishes with the
// values it was given, and one that starts after gets ErrElementDataClosed.
// Neither can touch the map once another request has taken it.
type elementValues struct {
	mu     sync.RWMutex
	values typedmap.Map
}

// elementValuesPool holds the maps of closed BaseElementData for reuse.
// NewBaseElementData takes from it, and a Flow Data's Close gives back what
// it holds.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/resource-cleanup.md?plain=1#L87-L101
var elementValuesPool = sync.Pool{New: func() any {
	return &elementValues{values: typedmap.NewMap()}
}}

// NewBaseElementData gives a BaseElementData with no values, open for
// writing, whose map comes from a pool. The map is not safe for writing from
// several goroutines at once, because only the Flow Element that creates the
// instance writes it. Once that Flow Element has finished, several
// goroutines can read the instance at once.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/thread-safety.md?plain=1#L143-L164
func NewBaseElementData() *BaseElementData {
	return &BaseElementData{store: elementValuesPool.Get().(*elementValues)}
}

// pooled is Element Data that goes back to a pool when the Flow Data that
// holds it is closed.
type pooled interface{ release() }

// release closes d and gives its map back to the pool, unless d is shared.
// It waits for reads in progress to finish before it empties the map.
func (d *BaseElementData) release() {
	if d.shared.Load() || d.store == nil || !d.closed.CompareAndSwap(false, true) {
		return
	}
	s := d.store
	s.mu.Lock()
	typedmap.Clear(s.values)
	s.mu.Unlock()
	elementValuesPool.Put(s)
}

// Closed reports whether the Flow Data that held d has been closed, after
// which every read of d gives ErrElementDataClosed. Element Data that embeds
// BaseElementData and keeps values of its own checks it before it reads them.
func (d *BaseElementData) Closed() bool { return d.closed.Load() }

// closedError is the error a read of closed Element Data gives.
func closedError(propertyName string) error {
	return fmt.Errorf("cannot get '%s': %w", propertyName, ErrElementDataClosed)
}

// sharable is Element Data that can be marked as shared.
type sharable interface{ markShared() }

func (d *BaseElementData) markShared() { d.shared.Store(true) }

// sharedFlag is Element Data that records whether it is shared.
type sharedFlag interface{ isShared() bool }

func (d *BaseElementData) isShared() bool { return d.shared.Load() }

// isShared reports whether d is marked shared, as Element Data a cache holds
// is.
func isShared(d ElementData) bool {
	s, ok := d.(sharedFlag)
	return ok && s.isShared()
}

// MarkShared records that d is held beyond the Flow Data that holds it, as a
// cache holds Element Data for other requests, so it never goes back to a
// pool when that Flow Data is closed.
func MarkShared(d ElementData) {
	for d != nil {
		if s, ok := d.(sharable); ok {
			s.markShared()
			return
		}
		u, ok := d.(ElementDataUnwrapper)
		if !ok {
			return
		}
		d = u.UnwrapElementData()
	}
}

// Get returns the value of a Property by name, or an error if absent. Once
// the Flow Data that held d is closed, the error wraps ErrElementDataClosed.
func (d *BaseElementData) Get(propertyName string) (any, error) {
	s := d.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d.closed.Load() {
		return nil, closedError(propertyName)
	}
	v, ok := s.values.GetString(propertyName)
	if !ok {
		return nil, NewDataError("property '" + propertyName + "' is not present in this element data")
	}
	return v, nil
}

// Set stores a Property value. It panics with ErrElementDataClosed once the
// Flow Data that held the instance is closed. A call once the Flow Elements
// that write the instance have finished processing logs a warning, as
// WarnLateWrite does, and stores the value, unless a cache shares the
// instance with other requests, when the value is not stored.
func (d *BaseElementData) Set(propertyName string, value any) {
	if d.finished.Load() {
		d.setLate(propertyName, value)
		return
	}
	s := d.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d.closed.Load() {
		panic(closedSetError(propertyName))
	}
	s.values.AddString(propertyName, value)
}

// setLate stores a value written once the Flow Elements that write d have
// finished. It takes the lock for writing, because by then other goroutines
// may be reading d. A value for an instance a cache shares is not stored,
// because other requests read that instance.
func (d *BaseElementData) setLate(propertyName string, value any) {
	if d.closed.Load() {
		panic(closedSetError(propertyName))
	}
	if d.shared.Load() {
		d.warnLate(lateSharedSetMessage, propertyName)
		return
	}
	d.warnLate(lateSetMessage, propertyName)
	s := d.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.closed.Load() {
		panic(closedSetError(propertyName))
	}
	s.values.AddString(propertyName, value)
}

// closedSetError is what a write to closed Element Data panics with.
func closedSetError(propertyName string) error {
	return fmt.Errorf("cannot set '%s': %w", propertyName, ErrElementDataClosed)
}

// AsMap returns a copy of all Property values. It panics with an error that
// wraps ErrElementDataClosed once the Flow Data that held d is closed,
// because it has no error to return.
func (d *BaseElementData) AsMap() map[string]any {
	s := d.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	if d.closed.Load() {
		panic(fmt.Errorf("cannot read all values: %w", ErrElementDataClosed))
	}
	return s.values.AsMap()
}

// GetPropertyAs retrieves a Property value from Element Data and converts it to
// T. It is the strongly-typed accessor analogue described in access-to-results.
func GetPropertyAs[T any](d ElementData, propertyName string) (T, error) {
	var zero T
	raw, err := d.Get(propertyName)
	if err != nil {
		return zero, err
	}
	v, ok := raw.(T)
	if !ok {
		return zero, NewDataError("property '" + propertyName + "' is not of the requested type")
	}
	return v, nil
}
