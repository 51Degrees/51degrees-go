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

package core_test

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// lockedBuffer keeps what a logger writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// valueElement adds Element Data under the key "a" holding one value.
type valueElement struct{ *core.BaseElement }

func (e *valueElement) Process(fd core.FlowData) error {
	fd.GetOrAdd("a", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	}).Set("value", "a")
	return nil
}

// writeLate writes to d, from one place in the code.
func writeLate(d core.ElementData) { d.Set("value", "from writeLate") }

// writeLateElsewhere writes to d, from another place in the code.
func writeLateElsewhere(d core.ElementData) { d.Set("value", "from elsewhere") }

// A late write is logged once for each place in the code that makes it,
// naming that place, however many requests make it.
func TestALateWriteIsLoggedOnceForEachPlaceInTheCode(t *testing.T) {
	log := &lockedBuffer{}
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(slog.NewTextHandler(log, nil))).
		AddFlowElement(&valueElement{core.NewBaseElement("a", nil, nil)}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for i := 0; i < 3; i++ {
		fd := p.CreateFlowData()
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		d, _ := fd.Get("a")
		writeLate(d)
		writeLateElsewhere(d)
		if v, _ := d.Get("value"); v != "from elsewhere" {
			t.Errorf("value = %v, want from elsewhere", v)
		}
	}
	text := log.String()
	if n := strings.Count(text, "level=WARN"); n != 2 {
		t.Errorf("%d warnings were logged, want 2. The log is:\n%s", n, text)
	}
	for _, place := range []string{"core_test.writeLate ",
		"core_test.writeLateElsewhere "} {
		if strings.Count(text, place) != 1 {
			t.Errorf("the log does not name %q once. The log is:\n%s",
				place, text)
		}
	}
}
