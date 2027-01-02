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

package usagesharing

import (
	"encoding/xml"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// modulePrefix starts the path of every Go module 51Degrees publishes.
const modulePrefix = "github.com/51Degrees/"

// develVersion is the version Go gives a module built from its folder rather
// than from a release.
const develVersion = "(devel)"

// packageVersion is a 51Degrees module in use and the version of it in use.
type packageVersion struct {
	path    string
	version string
}

// linkedPackages gives the 51Degrees modules linked into the program, from
// its build information.
func linkedPackages() []packageVersion {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return packagesIn(info)
}

// packagesIn gives the 51Degrees modules among those a program was built
// with, each once and in path order, with the version of the one in use.
// packagesUsed gives those of them that one Pipeline uses. The program's own
// module is left out, as it is not a package the program uses.
// See https://github.com/51Degrees/specifications/blob/e36d54620caa31745059208b9c09d0ae91e86f05/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L199-L207
func packagesIn(info *debug.BuildInfo) []packageVersion {
	seen := make(map[string]bool)
	var out []packageVersion
	for _, d := range info.Deps {
		if d == nil || !strings.HasPrefix(d.Path, modulePrefix) || seen[d.Path] {
			continue
		}
		seen[d.Path] = true
		out = append(out, packageVersion{path: d.Path, version: inUse(d)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// requires is the 51Degrees modules that each module requires, apart from the
// pipeline module, which every Pipeline uses. Go's build information does not
// say which module requires which.
var requires = map[string][]string{
	"github.com/51Degrees/51degrees-go/device-detection/v4": {
		"github.com/51Degrees/51degrees-go/common/v4"},
	"github.com/51Degrees/51degrees-go/ip-intelligence/v4": {
		"github.com/51Degrees/51degrees-go/common/v4"},
}

// elementPackages gives the package path of each of elements and of the
// members of the groups among them.
func elementPackages(elements []core.FlowElement) []string {
	var paths []string
	for _, el := range elements {
		paths = append(paths, packagePath(el))
		if group, ok := el.(interface{ Children() []core.FlowElement }); ok {
			paths = append(paths, elementPackages(group.Children())...)
		}
	}
	return paths
}

// packagePath gives the path of the package that holds the type of v.
func packagePath(v any) string {
	t := reflect.TypeOf(v)
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.PkgPath()
}

// packagesUsed gives the modules in linked that a Pipeline uses, being the one
// that holds the Pipeline, those that hold its Flow Elements, whose package
// paths are elements, and those they require. What a Flow Element from any
// other module requires is not known, so linked is given whole when there is
// one.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L354-L371
func packagesUsed(linked []packageVersion, elements []string) []packageVersion {
	used := make(map[string]bool)
	for _, path := range append([]string{packagePath(&Element{})}, elements...) {
		module := ""
		for _, p := range linked {
			if strings.HasPrefix(path, p.path+"/") {
				module = p.path
			}
		}
		if module == "" {
			return linked
		}
		used[module] = true
		for _, required := range requires[module] {
			used[required] = true
		}
	}
	var out []packageVersion
	for _, p := range linked {
		if used[p.path] {
			out = append(out, p)
		}
	}
	return out
}

// inUse gives the version of a module that the program was built with. A
// module replaced by another release is that release, and one replaced by a
// folder, or built from its folder in a workspace, is (devel).
func inUse(d *debug.Module) string {
	version := d.Version
	if d.Replace != nil {
		version = d.Replace.Version
	}
	if version == "" {
		return develVersion
	}
	return version
}

// writePackage writes a module in use as a Package element, named by its
// module path, holding its version.
func writePackage(b *strings.Builder, p packageVersion) {
	b.WriteString(`<Package Name="`)
	xml.EscapeText(b, []byte(p.path))
	b.WriteString(`">`)
	xml.EscapeText(b, []byte(p.version))
	b.WriteString("</Package>")
}
