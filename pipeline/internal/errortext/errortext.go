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

// Package errortext gives the text of a log entry that is written after the
// request it is about, or on another goroutine.
package errortext

// Keeper returns a function that gives a text as each ErrorLogTexter of the
// Pipeline gives it for a log entry, for data, a core.FlowData. What a KeptTexter
// leaves out is worked out before Keeper returns. Another one reads a copy of
// data, whose Element Data holds nothing once data is closed. The function can
// be called from any goroutine. Package core sets it.
var Keeper func(data any) func(text string) string

// Kept is a type only the packages of this module can name.
type Kept struct{}

// KeptTexter is an ErrorLogTexter whose values can be used up while a request
// is processed, such as the transaction the Cloud Request Engine keeps for a
// page. data is a core.FlowData. The function it returns leaves out the values
// as they are now, can be called from any goroutine, and doesn't read data.
type KeptTexter interface {
	KeepErrorLogText(kept Kept, data any) func(text string) string
}
