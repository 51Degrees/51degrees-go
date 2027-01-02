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
package humanconfidence_test

import (
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/humanconfidence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// failing fails with a text of its own.
type failing struct {
	*core.BaseElement
	text string
}

func (f failing) Process(core.FlowData) error { return errors.New(f.text) }

// In a Pipeline with no Cloud Request Engine the sealed result and the
// transaction are hidden in the entry about another Flow Element's error,
// whichever of the two elements comes first.
func TestALogEntryWithNoCloudRequestEngineHidesWhatTheRequestHolds(t *testing.T) {
	const sealed, transaction, challenge = "sealed/result+0123456789", "a-transaction-1234", "a-challenge-1234"
	for _, first := range []bool{true, false} {
		engine := humanconfidence.New(nil)
		other := failing{core.NewBaseElement("failing", nil, nil),
			"mine " + sealed + " " + transaction + " " + challenge}
		elements := []core.FlowElement{engine, other}
		if first {
			elements = []core.FlowElement{other, engine}
		}
		var log strings.Builder
		b := core.NewPipelineBuilder().
			SetLogger(slog.New(slog.NewTextHandler(&log, nil))).
			SetSuppressProcessExceptions(true)
		for _, e := range elements {
			b.AddFlowElement(e)
		}
		p, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		fd := p.CreateFlowData()
		fd.AddEvidence("query.humanconfidence", sealed)
		fd.AddEvidence("query.Transaction", transaction)
		fd.AddEvidence("header.challenge", challenge)
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(log.String(), "mine ") {
			t.Fatalf("the log is %q, want the element's error in it", log.String())
		}
		for _, value := range []string{sealed, transaction, challenge} {
			if strings.Contains(log.String(), value) {
				t.Errorf("failing element first %v: the log has %q", first, value)
			}
		}
		p.Close()
	}
}

// Where the Pipeline has a Cloud Request Engine the License Key is found
// first, though a sealed result overlaps it and that engine comes later.
func TestTheLicenseKeyIsFoundBeforeASealedResultThatOverlapsIt(t *testing.T) {
	c := newFakeCloud(t)
	cre, err := requestengine.NewBuilder().
		SetResourceKey(testResource).SetLicenseKey("SECRET+KEY123").
		SetDataEndpoint(c.server.URL + "/json").SetHTTPClient(c.server.Client()).
		SetDiscoveryState(&requestengine.DiscoveryState{EvidenceKeys: []string{}, Products: map[string]requestengine.ProductMeta{}}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(slog.NewTextHandler(&log, nil))).
		SetSuppressProcessExceptions(true).
		AddFlowElement(humanconfidence.New(nil)).
		AddParallel(cre, failing{core.NewBaseElement("failing", nil, nil), "mine sealed-SECRET+KEY123"}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("query.humanconfidence", "sealed-SECRET")
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "mine ") || strings.Contains(log.String(), "KEY123") {
		t.Errorf("the log is %q", log.String())
	}
}
