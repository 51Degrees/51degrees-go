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

package ipi_onpremise

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// Any number given as the Concurrency build parameter builds the engine. One
// outside 0 to 65535 is brought to the nearest of the two, and logged.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/ip-intelligence-specification/pipeline-elements/ip-intelligence-on-premise.md?plain=1#L626
func TestAnyNumberIsAConcurrency(t *testing.T) {
	for _, c := range []struct {
		given any
		want  uint16
		warns bool
	}{
		{0, 0, false},
		{float64(3), 3, false},
		{"65535", 65535, false},
		{65536, 65535, true},
		{float64(65536), 65535, true},
		{1e30, 65535, true},
		{"100000000000000000000", 65535, true},
		{-1, 0, true},
		{"-1", 0, true},
		{-1e30, 0, true},
	} {
		log := &bytes.Buffer{}
		element, err := Factory(map[string]any{
			"DataFile":    compatibleDataFile(t),
			"AutoUpdate":  false,
			"Concurrency": c.given,
		}, slog.New(slog.NewTextHandler(log, nil)))
		if err != nil {
			t.Errorf("a Concurrency of %v gave %v", c.given, err)
			continue
		}
		if got := concurrencyOf(element.(*PipelineEngine)); got != c.want {
			t.Errorf("a Concurrency of %v is %d, want %d", c.given, got, c.want)
		}
		if err := element.Close(); err != nil {
			t.Error(err)
		}
		if got := strings.Contains(log.String(), "level=WARN"); got != c.warns {
			t.Errorf("a Concurrency of %v logged a warning %v, want %v. The "+
				"log is:\n%s", c.given, got, c.warns, log)
		}
	}
	for _, given := range []any{"many", "NaN", true} {
		element, err := Factory(map[string]any{
			"DataFile":    compatibleDataFile(t),
			"AutoUpdate":  false,
			"Concurrency": given,
		}, nil)
		if err == nil {
			element.Close()
			t.Errorf("a Concurrency of %v built the engine, want an error",
				given)
		}
	}
}
