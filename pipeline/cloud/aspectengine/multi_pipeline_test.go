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

package aspectengine

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/missingproperty"
)

// oneProperty is a stand-in cloud service whose device product has the one
// Property name.
func oneProperty(t *testing.T, name string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"Products":{"device":{"DataTier":"CloudV4","Properties":[`+
			`{"Name":%q,"Type":"String","Category":"Device"}]}}}`, name)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["header.user-agent"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"device":{%q:"x"}}`, name)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// One Cloud Aspect Engine in two Pipelines gives each Pipeline the Properties
// of that Pipeline's own Cloud Request Engine, in a parallel group too, and
// the message for a missing Property names them.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/advanced-features/multi-pipeline-elements.md?plain=1#L16-L19
func TestOneCloudEngineInTwoPipelines(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		t.Run(fmt.Sprintf("grouped=%v", grouped), func(t *testing.T) {
			engine := &sectionEngine{NewBaseCloudAspectEngine("device", quietLogger())}
			var el core.FlowElement = engine
			if grouped {
				el = core.NewParallelElements(quietLogger(), engine)
			}
			first := cloudPipeline(t, oneProperty(t, "ismobile"), el)
			second := cloudPipeline(t, oneProperty(t, "platformname"), el)
			for _, run := range []struct {
				p    core.Pipeline
				want []string
			}{
				{second, []string{"platformname"}},
				{first, []string{"ismobile"}},
			} {
				if got := deviceProperties(run.p); !reflect.DeepEqual(got, run.want) {
					t.Errorf("the Pipeline's device Properties are %v, want %v",
						got, run.want)
				}
				checkMissing(t, processed(t, run.p, "device"), "ScreenWidth",
					missingproperty.ForPropertyNotAccessible("ScreenWidth",
						"device", run.want))
			}
		})
	}
}

// A Pipeline whose own Cloud Request Engine does not know its Properties yet
// has none of the engine's, and has them once a request has fetched them.
func TestTheSecondPipelineWaitsForItsOwnProperties(t *testing.T) {
	var healthy atomic.Bool
	engine := &sectionEngine{NewBaseCloudAspectEngine("device", quietLogger())}
	cloudPipeline(t, oneProperty(t, "platformname"), engine)
	second := cloudPipeline(t, switchedCloud(t, &healthy), engine)
	if got := deviceProperties(second); len(got) != 0 {
		t.Errorf("the device Properties are %v before they are known", got)
	}
	healthy.Store(true)
	processed(t, second, "device")
	want := []string{"hardwarevendor", "ismobile"}
	if got := deviceProperties(second); !reflect.DeepEqual(got, want) {
		t.Errorf("the device Properties are %v once fetched, want %v", got, want)
	}
}

// listingEngine is a Cloud Aspect Engine that gives a Property list of its
// own.
type listingEngine struct{ *sectionEngine }

func (e *listingEngine) Properties() []core.PropertyMetadata {
	return []core.PropertyMetadata{{Name: "own", Element: e, Available: true}}
}

// An engine whose Properties method gives a list of its own has that list in
// every Pipeline.
func TestAnEnginesOwnPropertyListIsKept(t *testing.T) {
	engine := &listingEngine{&sectionEngine{
		NewBaseCloudAspectEngine("device", quietLogger())}}
	for _, name := range []string{"ismobile", "platformname"} {
		p := cloudPipeline(t, oneProperty(t, name), engine)
		if got := deviceProperties(p); !reflect.DeepEqual(got, []string{"own"}) {
			t.Errorf("the device Properties are %v, want [own]", got)
		}
	}
}
