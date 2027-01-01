// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

import "time"

// The fake API answers at once: the tests do not wait between two looks the
// way the provider does against the platform.
func init() {
	domainPollInterval = 20 * time.Millisecond
	exposurePollInterval = 20 * time.Millisecond
	diskPollInterval = 20 * time.Millisecond
	clusterPollInterval = 20 * time.Millisecond
	workerPollInterval = 20 * time.Millisecond
	cachePollInterval = 20 * time.Millisecond
	tenantPollInterval = 20 * time.Millisecond
	marketplacePollInterval = 20 * time.Millisecond
}
