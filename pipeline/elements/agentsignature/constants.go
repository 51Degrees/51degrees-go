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

// Package agentsignature implements the Agent Signature Element, which reads
// the three HTTP request headers an automated agent sends when it signs its
// request under the IETF Web Bot Auth protocol, checks the signature against
// the public key the agent publishes, and reports what the signature proves.
// An agent here is a program that fetches pages on someone's behalf, such as
// a search crawler or a tool that reads pages for a person.
//
// The Element Data, under the key agent-signature, holds twelve Properties.
// AgentSignature is the status, one of Absent, Invalid, Unverified, Timeout
// and Verified, and AgentSignatureReason says why. Both always have a value.
// The other ten carry the details the signature, the key directory and the
// agent card give, and each says why where it has no value. Almost no
// traffic is signed today, so a request with no signature reports Absent,
// which is never evidence against the request. The Element never fails a
// request, whatever the headers hold.
//
// A request that carries a Web Bot Auth signature says it was sent by an
// automated agent, whether or not the signature checks out. So where Device
// Detection ran before the Element, the Element sets IsCrawler to true in
// the device Element Data for such a request, whatever Device Detection
// found from the User-Agent, and Human Confidence after it gives Low. A
// request carries a Web Bot Auth signature when it has both the Signature
// and Signature-Input headers, a Signature-Input member whose value is an
// Inner List tagged web-bot-auth, and a Signature member of the same label
// whose value is a Byte Sequence. Add the Element after Device Detection and
// outside any parallel group.
//
// The first request from an agent starts one fetch of the agent's key
// directory and waits for at most the wait budget, 350 milliseconds by
// default. Where the fetch has not finished by then the request reports
// Timeout and the fetch carries on, so a later request from that agent finds
// the keys. The directories are held in a bounded cache.
//
// The registries of agent cards, where any are configured, are read in the
// background, and a registry or card counts for an hour after it was fetched.
// One that could not be fetched is tried again after an hour too, once a
// signature that names a key address arrives, and only the card Properties are
// affected.
//
// The Element's own client resolves each host itself, connects only to an
// address that passes the fetch address rule, and uses no proxy, whatever
// the environment's proxy settings say. A deployment whose outbound HTTPS
// must go through a proxy sets its own client with Builder.SetHTTPClient,
// which the Element uses exactly as given. That can be done in code only,
// not from a configuration file.
//
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md
package agentsignature

import "time"

// The names of the three signature headers, without a prefix.
const (
	EvidenceSignatureName      = "signature"
	EvidenceSignatureInputName = "signature-input"
	EvidenceSignatureAgentName = "signature-agent"
)

// The Evidence keys of a request that arrived directly.
const (
	EvidenceSignatureKey      = "header.signature"
	EvidenceSignatureInputKey = "header.signature-input"
	EvidenceSignatureAgentKey = "header.signature-agent"
	EvidenceHostKey           = "header.host"
	EvidenceProtocolKey       = "header.protocol"
)

// DataKey is the key of the Element Data.
const DataKey = "agent-signature"

// The names of the Properties.
const (
	PropertyStatus       = "AgentSignature"
	PropertyReason       = "AgentSignatureReason"
	PropertyAgent        = "AgentSignatureAgent"
	PropertyKeyID        = "AgentSignatureKeyId"
	PropertyAlgorithm    = "AgentSignatureAlgorithm"
	PropertyCreated      = "AgentSignatureCreated"
	PropertyExpires      = "AgentSignatureExpires"
	PropertyNonce        = "AgentSignatureNonce"
	PropertyPurpose      = "AgentSignaturePurpose"
	PropertyName         = "AgentSignatureName"
	PropertyProductToken = "AgentSignatureProductToken"
	PropertyCardURL      = "AgentSignatureCardUrl"
)

// The statuses AgentSignature gives.
const (
	// StatusAbsent is given where the request carried no signature headers, or
	// only empty ones, which is the ordinary case and never evidence against
	// the request.
	StatusAbsent = "Absent"
	// StatusInvalid is given where the request carried a signature and the
	// signature, or one of the headers carrying it, is wrong.
	StatusInvalid = "Invalid"
	// StatusUnverified is given where the request carried a signature that
	// could not be checked, which is not evidence against the agent.
	StatusUnverified = "Unverified"
	// StatusTimeout is given where the key directory was still being fetched
	// when the wait budget ran out. The fetch continues, so a later request
	// finds the result.
	StatusTimeout = "Timeout"
	// StatusVerified is given where the signature checked out against a key
	// the agent publishes.
	StatusVerified = "Verified"
)

// The reason codes AgentSignatureReason gives.
const (
	// ReasonNoSignature: neither Signature nor Signature-Input was present,
	// or each was empty.
	ReasonNoSignature = "NoSignature"
	// ReasonMalformed: one of the two headers was present without the
	// other, one of the three headers could not be read, or a signature
	// named one component identifier more than once.
	ReasonMalformed = "Malformed"
	// ReasonTagMismatch: no signature carried the web-bot-auth tag.
	ReasonTagMismatch = "TagMismatch"
	// ReasonMissingParameter: one of created, expires and keyid was missing.
	ReasonMissingParameter = "MissingParameter"
	// ReasonExpired: the signature had expired, or was valid for longer than
	// the maximum lifetime.
	ReasonExpired = "Expired"
	// ReasonNotYetValid: the signature was created further in the future
	// than the clock skew allows.
	ReasonNotYetValid = "NotYetValid"
	// ReasonNoAgent: the signature named no agent, so there was nowhere to
	// fetch a key from.
	ReasonNoAgent = "NoAgent"
	// ReasonInlineDirectory: the agent carried its key set inline in a data:
	// URI and inline key sets are not accepted.
	ReasonInlineDirectory = "InlineDirectory"
	// ReasonUnboundSignature: the signature covered neither @authority nor
	// @target-uri, so nothing ties it to the request it arrived on.
	ReasonUnboundSignature = "UnboundSignature"
	// ReasonComponentUnavailable: the signature covered part of the request
	// the Element does not read, or the Evidence cannot rebuild.
	ReasonComponentUnavailable = "ComponentUnavailable"
	// ReasonForwardedNotTrusted is given where the request had no signature
	// headers and its query string or form holds a signature another server
	// passed on, which is not checked because forwarded Evidence is not trusted.
	ReasonForwardedNotTrusted = "ForwardedNotTrusted"
	// ReasonDirectoryPending: the key directory was still being fetched when
	// the wait budget ran out.
	ReasonDirectoryPending = "DirectoryPending"
	// ReasonDirectoryUnavailable: the key directory could not be fetched or
	// could not be read.
	ReasonDirectoryUnavailable = "DirectoryUnavailable"
	// ReasonUnknownKey: the key directory holds no key with the key id the
	// signature names, which is evidence that the key was withdrawn.
	ReasonUnknownKey = "UnknownKey"
	// ReasonKeyExpired: the key was not valid when the signature was made.
	ReasonKeyExpired = "KeyExpired"
	// ReasonUnsupportedAlgorithm: the Element does not verify the algorithm.
	ReasonUnsupportedAlgorithm = "UnsupportedAlgorithm"
	// ReasonBaseTooLarge: the signature base would have held more than 64
	// KB, so the signature was not checked.
	ReasonBaseTooLarge = "BaseTooLarge"
	// ReasonSignatureMismatch: the signature did not check out against the
	// key the agent publishes.
	ReasonSignatureMismatch = "SignatureMismatch"
	// ReasonVerified: the signature checked out against a key the agent
	// publishes.
	ReasonVerified = "Verified"
)

// TagWebBotAuth is the tag a Web Bot Auth request signature carries.
const TagWebBotAuth = "web-bot-auth"

// TagDirectory is the tag of the signature over a key directory response.
const TagDirectory = "http-message-signatures-directory"

// DeviceDataKey is the key of the Device Detection Element Data, which the
// Element shares so that it can set PropertyIsCrawler in it.
const DeviceDataKey = "device"

// PropertyIsCrawler is the Device Detection Property the Element sets to true
// for a request that carries a Web Bot Auth signature, verified or not.
const PropertyIsCrawler = "IsCrawler"

// DirectoryPath is the path a key directory is served from, relative to the
// origin a Signature-Agent member of type directory names.
const DirectoryPath = "/.well-known/http-message-signatures-directory"

// The media types of the documents the Element fetches.
const (
	DirectoryMediaType = "application/http-message-signatures-directory+json"
	JSONMediaType      = "application/json"
	RegistryMediaType  = "text/plain"
)

// The types a Signature-Agent member can have.
const (
	AgentTypeDirectory = "directory"
	AgentTypeJWKSURI   = "jwks_uri"
	AgentTypeCIMD      = "cimd"
)

// The RFC 9421 names of the algorithms.
const (
	AlgorithmEd25519         = "ed25519"
	AlgorithmRSAPSSSHA512    = "rsa-pss-sha512"
	AlgorithmECDSAP256SHA256 = "ecdsa-p256-sha256"
	// AlgorithmHMACSHA256 is never verified, because the Web Bot Auth
	// protocol forbids shared secrets.
	AlgorithmHMACSHA256 = "hmac-sha256"
)

// The defaults of the builder.
const (
	DefaultCacheSize                 = 1000
	DefaultCacheLifetime             = 24 * time.Hour
	DefaultNegativeCacheLifetime     = 5 * time.Minute
	DefaultWaitBudget                = 350 * time.Millisecond
	DefaultFetchTimeout              = 5 * time.Second
	DefaultClockSkew                 = 60 * time.Second
	DefaultMaxLifetime               = time.Duration(0)
	DefaultAllowLegacySignatureAgent = true
	DefaultAllowInlineDirectory      = false
	DefaultTrustForwardedEvidence    = false
	DefaultMaxResponseBytes          = 256 * 1024
)

// MaximumPeriod is the longest any period setting may be.
const MaximumPeriod = 365 * 24 * time.Hour

// maximumFetchesRunning is the most key directory fetches one Element runs at
// once, each with up to two goroutines and a connection. A fetch ends at the
// fetch timeout, but a request the HTTP client still has then counts as one of
// them until the client returns. A fetch that cannot start reports
// DirectoryUnavailable, and a later request tries again. The reads of
// the registries and their cards are not among them. The read of one registry
// runs one fetch at a time, and ends where the client does not return from one.
const maximumFetchesRunning = 64

// clientGrace is how long after the end of a fetch the read of a registry
// waits for the HTTP client to return from it. A client that stops by itself
// returns at about the same moment.
const clientGrace = time.Second

// maximumResponseHeaderBytes is the most the Element's own client reads of
// the headers of a response, which is the .NET HttpClientHandler default of
// 64 KB, so a key directory cannot hold a fetch with megabytes of headers.
const maximumResponseHeaderBytes = 64 * 1024

// idleConnectionTimeout is how long the Element's own client keeps an idle
// connection to a key directory, as Go's default transport does.
const idleConnectionTimeout = 90 * time.Second

// maximumSignaturesChecked is the number of signatures tagged web-bot-auth
// one request has checked. The protocol draft's reverse proxy case sends two,
// and each can cost a directory wait.
const maximumSignaturesChecked = 3

// maximumLoggedKeys is the number of key ids and addresses remembered for
// the warnings written once each.
const maximumLoggedKeys = 1000

// warnedReset is how long the key ids and the addresses warned of are
// remembered, from the first in each set. The set is then emptied, so each can
// be warned of again. It is measured on the monotonic readings of the times the
// clock gives, so setting the system clock does not change it.
const warnedReset = 60 * time.Minute

// maximumLoggedCharacters is the most characters of a text from a request or
// a response that a line about a failed fetch holds.
const maximumLoggedCharacters = 200
