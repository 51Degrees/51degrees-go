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

package core_test

import (
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/browserderived"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/dd_cloud"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/hardwareprofile"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/humanconfidence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/agentsignature"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/javascriptbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/setheaders"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/translation"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/usagesharing"
)

// Each Flow Element of this module gives the module's path and a version.
// TestEveryPublishedFlowElementHasItsPackage finds one with neither.
func TestElementPackageOfEachFlowElement(t *testing.T) {
	for _, element := range []core.FlowElement{
		(*core.ParallelElements)(nil),
		(*requestengine.CloudRequestEngine)(nil),
		(*browserderived.Engine)(nil),
		(*dd_cloud.Engine)(nil),
		(*hardwareprofile.Engine)(nil),
		(*humanconfidence.Engine)(nil),
		(*agentsignature.Element)(nil),
		(*derivedproperty.Element)(nil),
		(*javascriptbuilder.Element)(nil),
		(*jsonbuilder.Element)(nil),
		(*sequence.Element)(nil),
		(*setheaders.Element)(nil),
		(*translation.Engine)(nil),
		(*usagesharing.Element)(nil),
	} {
		name, version := core.ElementPackage(element)
		if name != "github.com/51Degrees/51degrees-go/pipeline/v4" || version == "" {
			t.Errorf("%T: got %q %q", element, name, version)
		}
	}
}
