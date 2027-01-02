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

package onpremise

import (
	"errors"
	"fmt"
	common_go "github.com/51Degrees/51degrees-go/common/v4"
	"github.com/51Degrees/51degrees-go/device-detection/v4/dd"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

type EngineOptions func(cfg *Engine) error

// WithDataFile sets the path to the local data file, this parameter is required to start the engine.
// The file must exist unless WithUpdateOnStart is enabled, which downloads it before the engine loads it.
func WithDataFile(path string) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetDataFile(filepath.Join(path))
		return nil
	}
}

// WithConfigHash allows to configure the Ipi matching algorithm.
// See ddt.ConfigIpi type for all available settings:
// PerformanceProfile, Drift, Difference, Concurrency
// By default initialized with ddt.Balanced performance profile
// ddt.NewConfigIpi(ddt.Balanced)
func WithConfigHash(configHash *dd.ConfigHash) EngineOptions {
	return func(cfg *Engine) error {
		cfg.config = configHash
		return nil
	}
}

// WithLicenseKey sets the license key to use when pulling the data file
// this option can only be used when using the default data file url from 51Degrees, it will be appended as a query parameter
func WithLicenseKey(key string) EngineOptions {
	return func(cfg *Engine) error {
		if !cfg.isDefaultDataFileUrl() {
			return errors.New("license key can only be set when using default data file url")
		}

		cfg.licenseKey = key
		return nil
	}
}

// WithProduct sets the product that every request for a data file asks
// for, as the Distributor spells it, such as V4TAC. An empty product,
// which is the default, is no product. It is added to the default data file
// URL with the license key, and to a URL WithDataUpdateUrl gives unless that
// URL names a product already, in either order. A 300 (Multiple Choices)
// response to a request that names a product is an error, so the product of
// the loaded data file is not asked for in its place.
func WithProduct(product string) EngineOptions {
	return func(cfg *Engine) error {
		cfg.product = product
		return nil
	}
}

// WithDataUpdateUrl sets a custom URL to download the data file from
func WithDataUpdateUrl(urlStr string) EngineOptions {
	return func(cfg *Engine) error {
		if _, err := url.ParseRequestURI(urlStr); err != nil {
			return updateURLError(err, urlStr)
		}

		cfg.SetDataFileUrl(urlStr)

		return nil
	}
}

// updateURLError returns err with license keys masked.
func updateURLError(err error, rawURL string) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = common_go.MaskLicenseKeysIn(urlErr.URL, common_go.LicenseKeysInURL(rawURL))
	}
	return err
}

// WithMaxRetries sets the maximum number of retries to pull the data file if request fails
func WithMaxRetries(retries int) EngineOptions {
	return func(cfg *Engine) error {
		cfg.maxRetries = retries
		return nil
	}
}

// WithPollingInterval sets the interval in seconds to pull the data file
func WithPollingInterval(seconds int) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetDataFilePullEveryMs(seconds * 1000)
		return nil
	}
}

// WithLogging enables or disables the logger
func WithLogging(enabled bool) EngineOptions {
	return func(cfg *Engine) error {
		cfg.logger = cfg.SetLoggerEnabled(enabled)

		return nil
	}
}

// WithCustomLogger sets a custom logger
func WithCustomLogger(logger common_go.LogWriter) EngineOptions {
	return func(cfg *Engine) error {
		cfg.logger = cfg.SetCustomLogger(logger)

		return nil
	}
}

// WithFileWatch enables or disables file watching in case 3rd party updates the data file
// engine will automatically reload the data file when its published date is later than that of the data loaded,
// and an older file is loaded by RefreshData or a restart.  Default is true
func WithFileWatch(enabled bool) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetIsFileWatcherEnabled(enabled)
		return nil
	}
}

// WithUpdateOnStart enables or disables update on start
// if enabled, engine will pull the data file from the distributor (or custom URL) once initialized
// default is false
func WithUpdateOnStart(enabled bool) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetUpdateOnStartEnabled(enabled)

		return nil
	}
}

// WithUpdateCallback registers a callback that each check for an update of
// the data file reports to once it ends, with the data file's path and how
// the check ended: the update on start-up, each pull and each change the file
// watcher sees. A callback that panics is logged, and the checks carry on,
// apart from the update on start-up, where New returns the panic as an error.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/features/data-updates.md#reporting-each-check
func WithUpdateCallback(fn func(common_go.UpdateComplete)) EngineOptions {
	return func(cfg *Engine) error {
		if fn == nil {
			return errors.New("the update callback is nil")
		}
		cfg.OnUpdateComplete(fn)
		return nil
	}
}

// WithAutoUpdate enables or disables auto update
// default is true
// if enabled, engine will automatically pull the data file from the distributor or custom URL
// if disabled, the data file URL and the license key are used only by WithUpdateOnStart and CheckForUpdate
func WithAutoUpdate(enabled bool) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetIsAutoUpdateEnabled(enabled)

		return nil
	}
}

// WithTempDataCopy enables or disables creating a temp copy of the data file
// default is true
// if enabled, engine will create a temp copy of the data file and use it for detection rather than original data file
// if disabled, engine will use the original data file to initialize the manager
// this is useful when 3rd party updates the data file on the file system
func WithTempDataCopy(enabled bool) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetIsCreateTempDataCopyEnabled(enabled)

		return nil
	}
}

// WithTempDataDir sets the directory to store the temp data file
// default is system temp directory
func WithTempDataDir(dir string) EngineOptions {
	return func(cfg *Engine) error {
		dirFileInfo, err := os.Stat(dir)
		if err != nil {
			return fmt.Errorf("failed to get file path: %w", err)
		}

		if !dirFileInfo.IsDir() {
			return fmt.Errorf("path is not a directory: %s", dir)
		}

		cfg.SetTempDataDir(dir)
		return nil
	}
}

// WithRandomization sets the maximum random time in seconds added to each
// interval between data file pulls. A new time from 0 up to this maximum is
// drawn for each interval, so that several servers with the same setting do
// not pull the data file at the same time. The default is 10 minutes, and 0
// adds nothing.
func WithRandomization(seconds int) EngineOptions {
	return func(cfg *Engine) error {
		cfg.SetRandomization(seconds * 1000)
		return nil
	}
}

// WithIndexedProperties names the Properties, such as TAC and NativeModel,
// whose values are indexed to the profiles holding them when the data file
// loads and on each refresh, so ProfileIdsForPropertyValue finds them without
// reading every profile. Names are matched exactly.
func WithIndexedProperties(names ...string) EngineOptions {
	return func(cfg *Engine) error {
		cfg.indexedProperties = append([]string(nil), names...)
		return nil
	}
}

// WithProperties configures an Engine with a comma-separated list of manager properties derived from the provided slice.
func WithProperties(properties []string) EngineOptions {
	return func(cfg *Engine) error {
		if properties != nil {
			cfg.managerProperties = strings.Join(properties, ",")
		}

		return nil
	}
}
