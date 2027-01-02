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

package core

import (
	"runtime/debug"
	"testing"
)

const testModule = "github.com/51Degrees/51degrees-go/pipeline/v4"

// The module that holds a package is the one with the longest path that the
// package's path starts with, and its version is that of the one in use.
func TestModuleOfReadsTheBuildInformation(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Path: "example.com/app", Version: "v1.2.3"},
		Deps: []*debug.Module{
			nil,
			{Path: "example.com/app/inner", Version: "v0.1.0"},
			{Path: testModule, Version: "v4.6.2"},
			{Path: "example.com/replaced", Version: "v1.0.0",
				Replace: &debug.Module{Path: "example.com/fork", Version: "v1.0.1"}},
			{Path: "example.com/folder", Version: "v1.0.0",
				Replace: &debug.Module{Path: "../folder"}},
		},
	}
	for _, test := range []struct {
		name, pkg     string
		info          *debug.BuildInfo
		path, version string
	}{
		{"a dependency", testModule + "/core", info, testModule, "v4.6.2"},
		{"the package at the root", testModule, info, testModule, "v4.6.2"},
		{"the main module", "example.com/app/x", info, "example.com/app", "v1.2.3"},
		{"a module inside another", "example.com/app/inner/x", info,
			"example.com/app/inner", "v0.1.0"},
		{"a longer name", "example.com/application", info, "", ""},
		{"another release", "example.com/replaced/x", info,
			"example.com/replaced", "v1.0.1"},
		{"a folder", "example.com/folder/x", info,
			"example.com/folder", "(devel)"},
		{"no build information", testModule + "/core", nil,
			testModule, "(devel)"},
		{"no major version", "example.com/other/x", nil, "", ""},
		{"package main", "main", info, "", ""},
	} {
		path, version := moduleOf(test.pkg, test.info)
		if path != test.path || version != test.version {
			t.Errorf("%s: got %q %q, want %q %q", test.name,
				path, version, test.path, test.version)
		}
	}
}

// ModulePath and ModuleVersion are empty for a value with no type.
func TestModuleOfNil(t *testing.T) {
	if path, version := ModulePath(nil), ModuleVersion(nil); path != "" ||
		version != "" {
		t.Errorf("got %q %q, want neither", path, version)
	}
}
