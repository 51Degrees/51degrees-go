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

package hiding

import "errors"

// Error returns err itself where its message holds none of the values.
// Otherwise it returns an error with the message hidden that wraps err, so
// errors.Is, errors.As, and errors.Unwrap find err as it was.
func (v Values) Error(err error, mask func(found string) string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	hidden := v.Replace(text, mask)
	if hidden == text {
		return err
	}
	return &hiddenError{text: hidden, err: err}
}

// hiddenError gives an error another message.
type hiddenError struct {
	text string
	err  error
}

func (e *hiddenError) Error() string { return e.text }
func (e *hiddenError) Unwrap() error { return e.err }

// GoString returns the message, which is all that %#v prints.
func (e *hiddenError) GoString() string { return e.text }

// Timeout reports whether the error wrapped is a timeout.
func (e *hiddenError) Timeout() bool {
	var timeout interface{ Timeout() bool }
	return errors.As(e.err, &timeout) && timeout.Timeout()
}

// Temporary reports whether the error wrapped says it is temporary.
func (e *hiddenError) Temporary() bool {
	var temporary interface{ Temporary() bool }
	return errors.As(e.err, &temporary) && temporary.Temporary()
}
