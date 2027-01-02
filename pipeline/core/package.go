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
	"reflect"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
)

// PackageInfo is implemented by a Flow Element that says which package it is
// from. It is optional. Every Flow Element from a 51Degrees package has it. A
// Flow Element from any other package can have it, and runs the same without.
//
// Go promotes the methods of an embedded type, so call ElementPackage rather
// than these methods to read the package of a Flow Element.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/conceptual-overview.md?plain=1#L85-L121
type PackageInfo interface {
	// PackageName is the name the package is published under, which for Go
	// is the path of its module, such as
	// github.com/51Degrees/51degrees-go/pipeline/v4.
	PackageName() string
	// PackageVersion is the version of that module in use, such as v4.6.2.
	PackageVersion() string
}

// ElementPackage gives the package name and version of a Flow Element, or two
// empty strings where it has none. A Flow Element that embeds one from
// another package has none of its own unless it has its own PackageName and
// PackageVersion, so the embedded one's are not given for it.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/conceptual-overview.md?plain=1#L85-L121
func ElementPackage(element FlowElement) (name, version string) {
	info, ok := element.(PackageInfo)
	if !ok {
		return "", ""
	}
	name = info.PackageName()
	if name == "" || embedsFrom(reflect.ValueOf(element), name) {
		return "", ""
	}
	return name, info.PackageVersion()
}

var packageInfoType = reflect.TypeOf((*PackageInfo)(nil)).Elem()

// embedsFrom reports whether v is from outside the module and embeds, at any
// depth, a type from the module that has a PackageName to promote.
func embedsFrom(v reflect.Value, module string) bool {
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || inModule(v.Type().PkgPath(), module) {
		return false
	}
	for i := 0; i < v.NumField(); i++ {
		if !v.Type().Field(i).Anonymous {
			continue
		}
		field := v.Field(i)
		if field.Kind() == reflect.Interface {
			if !field.Type().Implements(packageInfoType) {
				continue
			}
			field = field.Elem()
		}
		if !field.IsValid() {
			continue
		}
		typ := field.Type()
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if inModule(typ.PkgPath(), module) &&
			reflect.PointerTo(typ).Implements(packageInfoType) {
			return true
		}
		if embedsFrom(field, module) {
			return true
		}
	}
	return false
}

// ModulePath gives the path of the Go module that holds the type of v, or of
// what v points to. It is what a Flow Element's PackageName returns, called
// with the Flow Element itself. It is empty for a type in package main, whose
// path Go does not keep.
func ModulePath(v any) string {
	path, _ := moduleOf(packagePath(v), buildInfo())
	return path
}

// ModuleVersion gives the version in use of the Go module that holds the type
// of v, or of what v points to, from the build information. It is what a Flow
// Element's PackageVersion returns, called with the Flow Element itself. It is
// (devel), as Go has it, for a module built from its folder, and where the
// build information has no version. It is empty where ModulePath is.
func ModuleVersion(v any) string {
	_, version := moduleOf(packagePath(v), buildInfo())
	return version
}

// buildInfo reads the program's build information once, and is nil where the
// program was built without it.
var buildInfo = sync.OnceValue(func() *debug.BuildInfo {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return info
})

// packagePath gives the import path of the package that declares the type of
// v, or of what v points to.
func packagePath(v any) string {
	typ := reflect.TypeOf(v)
	if typ == nil {
		return ""
	}
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ.PkgPath()
}

// develVersion is the version Go gives a module built from its folder rather
// than from a release.
const develVersion = "(devel)"

// majorVersion matches an import path up to the major version that ends the
// path of its module.
var majorVersion = regexp.MustCompile(`^.+?/v[0-9]+(?:/|$)`)

// moduleOf gives the module that holds a package, being the one with the
// longest path the package's starts with, and the version of it in use. A
// module replaced by another release has that release's version. Where info
// does not list the module, its path is the package's up to the major version.
func moduleOf(pkg string, info *debug.BuildInfo) (path, version string) {
	if info != nil {
		modules := append([]*debug.Module{&info.Main}, info.Deps...)
		for _, m := range modules {
			if m == nil || !inModule(pkg, m.Path) || len(m.Path) <= len(path) {
				continue
			}
			path, version = m.Path, m.Version
			if m.Replace != nil {
				version = m.Replace.Version
			}
		}
	}
	if path == "" {
		path = strings.TrimSuffix(majorVersion.FindString(pkg), "/")
	}
	if path != "" && version == "" {
		version = develVersion
	}
	return path, version
}

// inModule reports whether a package's path is in the module's.
func inModule(pkg, module string) bool {
	return module != "" &&
		(pkg == module || strings.HasPrefix(pkg, module+"/"))
}
