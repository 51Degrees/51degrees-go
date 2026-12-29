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

package ipi_onpremise

import (
	"errors"
	"fmt"

	common_go "github.com/51Degrees/51degrees-go/common/v4"
)

// CheckForUpdate checks for a newer data file now, and loads it when there is
// one, for an application that decides itself when to check. It works whether
// or not automatic updates and the file watcher are on.
//
// Where a data update URL is set it asks that URL for data published after
// the data loaded, and does not look at the data file. The default URL counts
// as set only with a license key, which it needs. Without a URL it checks the
// data file itself, and loads it when it is newer than the data loaded.
//
// The callbacks WithUpdateCallback registers hear how the check ended, such as
// AUTO_UPDATE_SUCCESS or AUTO_UPDATE_NOT_NEEDED. A check that failed returns
// its error, which is not logged, and the Engine goes on with the data it had.
// So does an error that a callback raises. RefreshData loads the data file
// whatever its published date.
//
// It is safe to call while the Engine processes and while an update runs. It
// returns once the check has ended, so a call that downloads a data file
// takes as long as the download does.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md#programmatic-update
func (e *Engine) CheckForUpdate() error {
	if e.stopped() {
		return errStopped
	}
	status, err := e.checkForUpdate()
	if err != nil && e.stopped() {
		return errStopped
	}
	callbackErr := e.ReportUpdateComplete(status)
	if err != nil {
		return err
	}
	return callbackErr
}

// checkForUpdate makes the check of CheckForUpdate and returns its status.
func (e *Engine) checkForUpdate() (common_go.UpdateStatus, error) {
	updateURL, err := e.updateURL()
	if err != nil {
		return common_go.UpdateUnknownError, err
	}
	if updateURL != "" {
		return e.CheckURL(e.checks, updateURL, func() (common_go.UpdateStatus, error) {
			tries, err := e.reload()
			return reloadStatus(err), reloadError(tries, err)
		})
	}
	tries, err := e.reloadIfNewer()
	if errors.Is(err, errNotNewer) || errors.Is(err, errLoadedMeanwhile) {
		return common_go.UpdateNotNeeded, nil
	}
	return reloadStatus(err), reloadError(tries, err)
}

// updateURL is the URL a check asks, with the license key and the product
// added as they are for automatic updates, or an empty string when none is
// set. The Distributor's URL with no license key counts as none.
func (e *Engine) updateURL() (string, error) {
	updateURL := e.GetDataFileUrl()
	var err error
	if e.isDefaultDataFileUrl() && e.hasDefaultDistributorParams() {
		if updateURL, err = withLicenseKey(updateURL, e.licenseKey); err != nil {
			return "", err
		}
	}
	if updateURL == "" || common_go.IsDistributorURLWithoutKey(updateURL) {
		return "", nil
	}
	complete, err := withProduct(updateURL, e.product)
	return complete, common_go.MaskLicenseKeysInError(err, common_go.LicenseKeysInURL(updateURL))
}

// reloadError gives the caller of a check the error of a reload that failed,
// with the message the specification's error table has for it.
func reloadError(tries int, err error) error {
	var p *reloadPanic
	if err == nil || errors.As(err, &p) {
		return err
	}
	return &common_go.CheckError{Err: err, Message: fmt.Sprintf("An error occurred when applying a "+
		"data update to engine '%s' after %d tries. Error detail: %v", engineTypeName, tries, err)}
}
