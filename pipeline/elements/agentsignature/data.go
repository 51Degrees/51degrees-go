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

package agentsignature

import (
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// Data is the Element Data of the Agent Signature Element, under DataKey.
// Every Property is an engines.AspectPropertyValue, so an absent detail says
// why it has no value. AgentSignature and AgentSignatureReason always have a
// value. AgentSignatureCreated and AgentSignatureExpires hold a time.Time
// and the others a string.
type Data struct {
	*core.BaseElementData
}

func newData() *Data { return &Data{BaseElementData: core.NewBaseElementData()} }

// text gives a Property holding text.
func (d *Data) text(name string) engines.AspectPropertyValue[string] {
	v, err := core.GetPropertyAs[engines.AspectPropertyValue[string]](d, name)
	if err != nil {
		return engines.NoValue[string](err.Error())
	}
	return v
}

// timeValue gives a Property holding a point in time.
func (d *Data) timeValue(name string) engines.AspectPropertyValue[time.Time] {
	v, err := core.GetPropertyAs[engines.AspectPropertyValue[time.Time]](d, name)
	if err != nil {
		return engines.NoValue[time.Time](err.Error())
	}
	return v
}

// AgentSignature gives the status, one of StatusAbsent, StatusInvalid,
// StatusUnverified, StatusTimeout and StatusVerified.
func (d *Data) AgentSignature() engines.AspectPropertyValue[string] {
	return d.text(PropertyStatus)
}

// AgentSignatureReason gives why the status is what it is, one of the
// Reason constants.
func (d *Data) AgentSignatureReason() engines.AspectPropertyValue[string] {
	return d.text(PropertyReason)
}

// AgentSignatureAgent gives the Signature-Agent member value exactly as the
// agent sent it.
func (d *Data) AgentSignatureAgent() engines.AspectPropertyValue[string] {
	return d.text(PropertyAgent)
}

// AgentSignatureKeyId gives the keyid signature parameter, being the
// thumbprint of the key the agent signed with.
func (d *Data) AgentSignatureKeyId() engines.AspectPropertyValue[string] {
	return d.text(PropertyKeyID)
}

// AgentSignatureAlgorithm gives the RFC 9421 name of the algorithm settled
// on, or the name the agent asked for where the Element does not verify it.
func (d *Data) AgentSignatureAlgorithm() engines.AspectPropertyValue[string] {
	return d.text(PropertyAlgorithm)
}

// AgentSignatureCreated gives the time the created parameter names.
func (d *Data) AgentSignatureCreated() engines.AspectPropertyValue[time.Time] {
	return d.timeValue(PropertyCreated)
}

// AgentSignatureExpires gives the time the expires parameter names.
func (d *Data) AgentSignatureExpires() engines.AspectPropertyValue[time.Time] {
	return d.timeValue(PropertyExpires)
}

// AgentSignatureNonce gives the nonce parameter. Checking that a nonce is
// never used twice is the caller's job.
func (d *Data) AgentSignatureNonce() engines.AspectPropertyValue[string] {
	return d.text(PropertyNonce)
}

// AgentSignaturePurpose gives what the agent says it uses fetched pages for,
// from the key directory, or from the agent card where the directory does
// not say.
func (d *Data) AgentSignaturePurpose() engines.AspectPropertyValue[string] {
	return d.text(PropertyPurpose)
}

// AgentSignatureName gives the client_name of the agent card.
func (d *Data) AgentSignatureName() engines.AspectPropertyValue[string] {
	return d.text(PropertyName)
}

// AgentSignatureProductToken gives the rfc9309-product-token of the agent
// card, being the name the agent answers to in a robots.txt file.
func (d *Data) AgentSignatureProductToken() engines.AspectPropertyValue[string] {
	return d.text(PropertyProductToken)
}

// AgentSignatureCardUrl gives the client_id of the agent card, which is the
// address the card was fetched from.
func (d *Data) AgentSignatureCardUrl() engines.AspectPropertyValue[string] {
	return d.text(PropertyCardURL)
}
