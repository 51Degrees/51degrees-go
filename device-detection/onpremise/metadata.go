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

package onpremise

import (
	"errors"
	"math"
	"reflect"
	"slices"

	"github.com/51Degrees/51degrees-go/device-detection/v4/dd"
)

// Properties gives the metadata of every Property the data file in use
// defines, with each one's category, description, type, the data tiers that
// hold it, and whether the engine was made with it. The match metric
// Properties follow them, in the Metrics component, each with the type
// DeviceData gives its value as. They are always available from DeviceData.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/device-detection-specification/usage-examples.md?plain=1#L148-L151
func (e *Engine) Properties() ([]dd.PropertyMetadata, error) {
	if !e.acquire() {
		return nil, errEngineStopped
	}
	defer e.release()
	if e.manager == nil {
		return nil, errors.New("the engine has no data loaded")
	}
	properties, err := e.manager.Properties()
	if err != nil {
		return nil, err
	}
	return append(properties, matchMetricProperties()...), nil
}

// metricsComponentId is the id of the Metrics component, the largest an id
// can be. The data file numbers its own components from 1.
const metricsComponentId = math.MaxUint8

// metricsComponent gives the component of the match metric Properties, which
// has no profiles, so its DefaultProfileId is noProfileId.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L467-L484
func metricsComponent() dd.ComponentMetadata {
	return dd.ComponentMetadata{
		Id:               metricsComponentId,
		Name:             "Metrics",
		DefaultProfileId: noProfileId,
		Properties:       slices.Clone(matchMetricNames),
	}
}

// matchMetricProperties gives the metadata of each match metric Property.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L467-L484
func matchMetricProperties() []dd.PropertyMetadata {
	all := make([]dd.PropertyMetadata, len(metricProperties))
	for i, metric := range metricProperties {
		valueType := reflect.TypeOf("")
		if metric.list {
			valueType = reflect.TypeOf([]string(nil))
		}
		all[i] = dd.PropertyMetadata{
			Name:        metric.name,
			Category:    matchMetricCategory,
			Description: metric.description,
			Type:        valueType,
			DataTiers:   slices.Clone(matchMetricTiers),
			Available:   true,
			IsList:      metric.list,
			ComponentId: metricsComponentId,
		}
	}
	return all
}
