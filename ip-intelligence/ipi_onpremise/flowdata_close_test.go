/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2026 51 Degrees Mobile Experts Limited, Davidson House,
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

package ipi_onpremise

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// Closing the Flow Data that holds a Data releases its native results at
// once, so a caller that only closes the Flow Data leaves nothing to the
// garbage collector.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/resource-cleanup.md?plain=1#L103-L107
func TestClosingTheFlowDataReleasesTheResults(t *testing.T) {
	fd := enginePipeline(t).CreateFlowData()
	fd.AddEvidence("query.client-ip", compatibleAddress)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	if !resultsHeld(data) {
		t.Fatal("the Data holds no native results before its Flow Data is " +
			"closed")
	}
	if err := fd.Close(); err != nil {
		t.Fatalf("Close gave %v", err)
	}
	if resultsHeld(data) {
		t.Error("the Data still holds its native results after its Flow " +
			"Data was closed")
	}
}

// core.CloseResources, which the web middleware calls when a request ends,
// releases the native results of a Data at once, and leaves the Data in its
// Flow Data. There a Property of the Engine read before gives the value read,
// and one not read before gives ErrDataFreed.
func TestCloseResourcesReleasesTheResults(t *testing.T) {
	fd := enginePipeline(t).CreateFlowData()
	fd.AddEvidence("query.client-ip", compatibleAddress)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	read, err := data.Get("asnname")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.CloseResources(fd); err != nil {
		t.Fatalf("CloseResources gave %v", err)
	}
	if resultsHeld(data) {
		t.Error("the Data still holds its native results after " +
			"CloseResources")
	}
	held, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("the Flow Data gave %v after CloseResources", err)
	}
	if v, err := held.Get("asnname"); err != nil || !reflect.DeepEqual(v, read) {
		t.Errorf("asnname, read before CloseResources, is %v with error %v "+
			"after it, want %v", v, err, read)
	}
	unread := propertyNotRead(data, "asnname")
	if v, err := held.Get(unread); !errors.Is(err, ErrDataFreed) {
		t.Errorf("%s, not read before CloseResources, is %v with error %v "+
			"after it, want %v", unread, v, err, ErrDataFreed)
	}
}

// propertyNotRead gives the first Property of the Engine, by name, other
// than read.
func propertyNotRead(d *Data, read string) string {
	names := make([]string, 0, len(d.positions))
	for name := range d.positions {
		if !strings.EqualFold(name, read) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names[0]
}
