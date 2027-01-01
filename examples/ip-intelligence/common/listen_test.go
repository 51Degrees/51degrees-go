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

package common

import (
	"net"
	"strconv"
	"testing"
)

// Test that Listen gives the port in use, being the one the variable names,
// or the one the system chooses when it names port 0.
func TestListenGivesThePortInUse(t *testing.T) {
	const variable = "_51DEGREES_EXAMPLE_HTTP_PORTS"
	t.Setenv(variable, "0")
	first, port, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	_, used, _ := net.SplitHostPort(first.Addr().String())
	first.Close()
	if port == 0 || strconv.Itoa(port) != used {
		t.Errorf("with port 0, Listen gives port %d, want %s", port, used)
	}

	t.Setenv(variable, used+",1")
	second, again, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
	if again != port {
		t.Errorf("with port %s, Listen gives port %d", used, again)
	}
}
