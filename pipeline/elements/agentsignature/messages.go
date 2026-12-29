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

// The messages a Property with no value carries, so that an absent detail
// never reads as an answer.
const (
	noValueAbsent    = "No signature headers were present in the request"
	noValueForwarded = "The signature was not in the request headers, so " +
		"this element did not check it."
	noValueNotSent   = "The signature did not carry this information"
	noValueMalformed = "The signature headers could not be read"
	noValueWrongTag  = "No signature in the request was made for automated " +
		"agent traffic"
	noValueNoAgent = "The signature named no agent, so there was nowhere to " +
		"fetch a key from"
	noValueUnbound = "The signature covered nothing that ties it to this " +
		"request, so it was not checked."
	noValueInlineDirectory = "The agent sent its key with the request rather " +
		"than publishing it, which this element does not accept."
	noValuePurposeNotRead = "The signature was not verified so the directory " +
		"was not read"
	noValuePurposeNotStated = "The agent does not say what its keys are for"
	noValueNoCard           = "No agent card available"
)

// The messages the Element logs.
const (
	logDirectoryFetchFailed = "The key directory at '%s' could not be read " +
		"because %s. The request reports the Unverified status, which is not " +
		"evidence against the agent."
	logReachabilityGood = "Agent signature verification reached the key " +
		"directory at '%s' at start up, so this deployment can fetch the " +
		"keys agents publish."
	logReachabilityBad = "Agent signature verification could NOT reach the " +
		"key directory at '%s' at start up because %s. Unless outbound HTTPS " +
		"is opened for this deployment, every signed request will report the " +
		"Unverified status with the DirectoryUnavailable reason, because no " +
		"agent's keys can be fetched. Signature checking is effectively " +
		"switched off until this is fixed."
	logCardFetchFailed = "The agent card at '%s' could not be read because " +
		"%s. The signature status is unaffected."
	logCardIgnored = "The agent card at '%s' is ignored, because the agent card " +
		"at '%s' names the same keys and was read first."
	logRegistryFetchFailed = "The agent card registry at '%s' could not be " +
		"read because %s. The signature status is unaffected."
	logRegistryReadEnded = "The read of the registry at '%s' ended early " +
		"because %s."
	logRegistryCardsNotRead = "%d of the %d agent cards in the registry at " +
		"'%s' could not be read."
	logRegistryIgnored = "The agent card registry at '%s' is ignored. The " +
		"element reads a registry only at an HTTPS address that carries no " +
		"user information and is not written as an IP address the element " +
		"does not connect to. The signature status is unaffected."
	logMillisecondKeyTimes = "The key directory at '%s' carried key times in " +
		"milliseconds where the standard uses seconds, so the times were " +
		"divided by 1,000."
	logDirectoryPending = "The key directory at '%s' had not been fetched " +
		"after %dms, so this request reports the Timeout status. The fetch " +
		"keeps running, so a later request from this agent finds the result."
	logDeviceDetectionAfter = "The Agent Signature Element is added before " +
		"Device Detection, so Device Detection replaces the IsCrawler the " +
		"element sets for a request with a Web Bot Auth signature. Add the " +
		"element after Device Detection."
	logDeviceDetectionBeside = "The Agent Signature Element is in a parallel " +
		"group with Device Detection, so the two write the same data at the " +
		"same time. Add the element after Device Detection and outside any " +
		"parallel group."
	logSharedSecretAlgorithm = "A request was signed with the shared secret " +
		"algorithm '%s' using key id '%s'. The Web Bot Auth protocol forbids " +
		"shared secrets, so the signature was not verified. This points at a " +
		"misconfigured agent and is worth an operator's attention."
)
