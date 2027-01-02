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

package requestengine

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// How the Cloud Request Engine redeems a sealed Human Confidence result in
// its one request for the Flow Data, and what that gives.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#redeeming-through-the-json-call

// HumanConfidenceEvidence is the Evidence that carries a sealed Human
// Confidence result, which the page sends to the publisher's server as the
// parameter humanconfidence.
const HumanConfidenceEvidence = "query.humanconfidence"

// The form fields of a redeem.
const (
	sealedResultField = "humanconfidence"
	transactionField  = "transaction"
	pageField         = "humanconfidencepage"
)

// transactionFields are the names a transaction is sent under, transaction
// and its older name challenge, which Evidence may not add beside the one
// the engine keeps.
var transactionFields = []string{transactionField, "challenge"}

// humanConfidenceProperties are the Requested Properties a redeem names, so
// the answer carries the Value and its source. They're added to the request
// only, and never to the list the report of Properties not returned uses.
var humanConfidenceProperties = []string{
	"derived.HumanConfidence", "derived.HumanConfidenceSource"}

// The messages HumanConfidenceSource gives, as its no-value message, where a
// sealed result isn't redeemed, worded as the specification words them.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
const (
	msgNothingRedeems = "No value: nothing in the Pipeline redeems the " +
		"sealed result. Add a Cloud Request Engine with a License Key valid " +
		"for Human Confidence, as the package documentation shows."
	msgNoLicenseKey = "No value: the Cloud Request Engine has no License " +
		"Key. Give it a License Key valid for Human Confidence."
	msgNoTransaction = "No value: no transaction is kept for this page. " +
		"Send the sealed result once, with its page id, to the server that " +
		"served the page."
	msgNoRequest = "No value: the Cloud Request Engine made no request, " +
		"because it is in a recovery period. Try again later."
	msgRequestFailed = "No value: the request to the remote server failed " +
		"or timed out. Check the connection to the remote server and try " +
		"again."
	msgNotCovered = "No value: the License Key does not cover " +
		"HumanConfidence. Use a License Key valid for Human Confidence."
	msgNoHumanConfidence = "No value: the remote server returned no " +
		"HumanConfidence. Check that the cloud endpoint supports Human " +
		"Confidence."
	msgUnknownHumanConfidence = "No value: the remote server returned a " +
		"HumanConfidence this package does not know. Update the package."
	msgNoSource = "No value: the remote server returned a " +
		"HumanConfidenceSource this package does not know. Update the package."
)

// NotRedeemed is the HumanConfidence of a request whose sealed result
// wasn't redeemed.
const NotRedeemed = "Medium"

// CarriesSealedResult reports whether fd's Evidence holds a sealed Human
// Confidence result, being HumanConfidenceEvidence with a value that isn't
// blank, as the cloud service decides blank.
func CarriesSealedResult(fd core.FlowData) bool {
	value, ok := fd.Evidence().Get(HumanConfidenceEvidence)
	return ok && !isBlank(valueToString(value))
}

// isBlank reports whether value is empty or only white space, as .NET's
// String.IsNullOrWhiteSpace decides, which is how the cloud service decides
// that a request carries no sealed result. The set is written out, so it
// stays the cloud service's whatever Unicode version Go moves to.
func isBlank(value string) bool {
	for _, c := range value {
		switch {
		case c >= '\u0009' && c <= '\u000D', c == ' ', c == '\u0085',
			c == '\u00a0', c == '\u1680', c >= '\u2000' && c <= '\u200a',
			c == '\u2028', c == '\u2029', c == '\u202f', c == '\u205f',
			c == '\u3000':
		default:
			return false
		}
	}
	return true
}

// HasLicenseKey reports whether the engine was given a License Key, which a
// sealed Human Confidence result needs to be redeemed.
func (e *CloudRequestEngine) HasLicenseKey() bool { return e.licenseKey != "" }

// HumanConfidencePage issues a page its id and transaction for a sealed
// Human Confidence result, keeping the transaction in the engine. The page
// loads the client script from the page's ScriptURL, and sends its ID back
// beside its sealed result as the parameter humanconfidencepage. It gives
// an error only where the platform gives no random bytes.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#the-transaction
func (e *CloudRequestEngine) HumanConfidencePage() (HumanConfidencePage, error) {
	return e.transactions.issue(e.now())
}

// humanConfidenceFields sets the Human Confidence fields of evidence, being
// what the request carries of all, the Evidence of fd, and gives the
// transaction to send and why a sealed result isn't redeemed.
//
// The page id is only for the engine, so it's never sent. Without a sealed
// result, a humanconfidence from any other Evidence, or a blank one, is left
// out, and where it wasn't blank the request's own transaction and challenge
// go too, so the cloud service is never asked to redeem with a transaction
// the request chose. With a sealed result, the request's transaction and
// challenge are left out, and the transaction kept for the page is taken,
// whether or not it's used, so it's used once. The request then redeems only
// where the engine has a License Key and the page has a transaction kept.
// Otherwise the sealed result is left out, and the message says why. Where no
// Flow Element in the Pipeline accepts the sealed result, the request doesn't
// carry it, so nothing redeems it and the transaction stays kept.
func (e *CloudRequestEngine) humanConfidenceFields(fd core.FlowData, all map[string]any, evidence map[string]string) (string, string) {
	page := ""
	if raw, ok := fd.Evidence().Get(PageEvidence); ok {
		page = valueToString(raw)
	}
	if !CarriesSealedResult(fd) {
		deleteFields(evidence, sealedResultField)
		if hasStraySealedResult(all) {
			deleteFields(evidence, transactionFields...)
		}
		return "", ""
	}
	deleteFields(evidence, transactionFields...)
	if !isAccepted(fd, HumanConfidenceEvidence) {
		deleteFields(evidence, sealedResultField)
		return "", msgNothingRedeems
	}
	transaction, kept := e.transactions.take(page, e.now())
	switch {
	case !e.HasLicenseKey():
		deleteFields(evidence, sealedResultField)
		return "", msgNoLicenseKey
	case !kept:
		deleteFields(evidence, sealedResultField)
		return "", msgNoTransaction
	}
	return transaction, ""
}

// isOtherResult reports whether key, in lower case, has the name of
// sealedResultField and isn't HumanConfidenceEvidence.
func isOtherResult(key string) bool {
	return key != HumanConfidenceEvidence &&
		isNamed(key, []string{sealedResultField})
}

// hasStraySealedResult reports whether all, the Evidence, holds a
// humanconfidence that isn't blank under any key, whether or not the request
// carries that key.
func hasStraySealedResult(all map[string]any) bool {
	for key, value := range all {
		if isOtherResult(strings.ToLower(key)) &&
			!isBlank(valueToString(value)) {
			return true
		}
	}
	return false
}

// deleteFields removes each field named, in any letter case.
func deleteFields(evidence map[string]string, names ...string) {
	for field := range evidence {
		for _, name := range names {
			if strings.EqualFold(field, name) {
				delete(evidence, field)
			}
		}
	}
}

// unansweredMessage gives why a sealed result fd carries isn't redeemed
// where its request isn't answered, the first that applies: no Flow Element
// in the Pipeline accepts it, once the keys the service lists are known, no
// License Key, no transaction kept for the page, then the request failed, or
// no request made where made is false because a recovery period held it back.
// It gives "" where fd carries no sealed result.
func (e *CloudRequestEngine) unansweredMessage(fd core.FlowData, made bool) string {
	if !CarriesSealedResult(fd) {
		return ""
	}
	page := ""
	if raw, ok := fd.Evidence().Get(PageEvidence); ok {
		page = valueToString(raw)
	}
	switch {
	case e.evidenceKeys.Load() != nil &&
		!isAccepted(fd, HumanConfidenceEvidence):
		return msgNothingRedeems
	case !e.HasLicenseKey():
		return msgNoLicenseKey
	case !e.transactions.holds(page, e.now()):
		return msgNoTransaction
	case made:
		return msgRequestFailed
	}
	return msgNoRequest
}

// SealedHumanConfidence gives the two Human Confidence Properties for a Flow
// Data that carries a sealed result, and false where it carries none. It
// waits for the request.
//
// Where the request redeemed the sealed result, HumanConfidence is the
// answer's High, Medium or Low, and HumanConfidenceSource its Passive or
// Active. Otherwise HumanConfidence is Medium, and HumanConfidenceSource has
// no value, with a message that says why: the cloud service's null reason
// where the answer gives one for the source, and the package's own message
// for the case where it doesn't. A read never fails and adds no error. A
// failed request is recorded once, as the Cloud Request Engine's error.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
func SealedHumanConfidence(fd core.FlowData) (string, engines.AspectPropertyValue[string], bool) {
	if !CarriesSealedResult(fd) {
		return "", engines.AspectPropertyValue[string]{}, false
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		return notRedeemed(msgNothingRedeems)
	}
	crd, ok := data.(*CloudRequestData)
	if !ok {
		return notRedeemed(msgNothingRedeems)
	}
	if crd.notRedeemed != "" {
		return notRedeemed(crd.notRedeemed)
	}
	if crd.task == nil {
		return notRedeemed(msgRequestFailed)
	}
	body, err := crd.Response()
	if err != nil {
		if namesHumanConfidence(err) {
			return notRedeemed(msgNotCovered)
		}
		return notRedeemed(msgRequestFailed)
	}
	return fromResponse(body)
}

func notRedeemed(message string) (string, engines.AspectPropertyValue[string], bool) {
	return NotRedeemed, engines.NoValue[string](message), true
}

// namesHumanConfidence reports whether err is the answer's errors list with
// an entry that names HumanConfidence, which says it isn't covered.
func namesHumanConfidence(err error) bool {
	var cre *CloudRequestError
	if !errors.As(err, &cre) || !cre.listed {
		return false
	}
	return strings.Contains(strings.ToLower(cre.Message), "humanconfidence")
}

// fromResponse reads the two Properties of an answer to a request that
// redeemed a sealed result.
func fromResponse(body string) (string, engines.AspectPropertyValue[string], bool) {
	root, ok := lowerKeys([]byte(body))
	if !ok {
		return notRedeemed(msgNoHumanConfidence)
	}
	derived, ok := lowerKeys(root["derived"])
	if !ok {
		return notRedeemed(msgNoHumanConfidence)
	}
	raw, ok := derived["humanconfidence"]
	if !ok {
		return notRedeemed(msgNoHumanConfidence)
	}
	var value string
	if json.Unmarshal(raw, &value) != nil || !IsHumanConfidenceValue(value) {
		return notRedeemed(msgUnknownHumanConfidence)
	}
	source, given := derived["humanconfidencesource"]
	var word string
	switch {
	case given && json.Unmarshal(source, &word) == nil &&
		(word == "Passive" || word == "Active"):
		return value, engines.NewAspectPropertyValue(word), true
	case !given || string(source) == "null":
		var reason string
		if json.Unmarshal(derived["humanconfidencesourcenullreason"], &reason) == nil &&
			reason != "" {
			return notRedeemed(reason)
		}
	}
	return notRedeemed(msgNoSource)
}

// IsHumanConfidenceValue reports whether value is one HumanConfidence can
// have, being exactly High, Medium or Low. Unknown isn't one, and nor is a
// sealed result.
func IsHumanConfidenceValue(value string) bool {
	switch value {
	case "High", "Medium", "Low":
		return true
	}
	return false
}
