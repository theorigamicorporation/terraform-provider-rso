// Copyright (c) The Origami Corporation
// SPDX-License-Identifier: LicenseRef-Proprietary

package provider

// The platform API spells a few values after the software behind it. The
// provider offers plain names for them and translates here. This file is the
// one place those spellings are written, and the one exception in
// internal/guard.

// Scale bounds of an app are revision annotations under these keys.
const (
	annMinScale = "autoscaling.knative.dev/minScale"
	annMaxScale = "autoscaling.knative.dev/maxScale"
)

// Listeners of an ingress route.
const (
	entryHTTPS = "https"
	entryHTTP  = "http"
)

var entryToAPI = map[string]string{entryHTTPS: "websecure", entryHTTP: "web"}

// Ways to obtain the certificate of an ingress route.
const (
	certificateDNS  = "dns"
	certificateHTTP = "http"
	certificateNone = "none"
)

var certificateToAPI = map[string]string{certificateDNS: "letsencrypt", certificateHTTP: "letsencrypt-http"}

// toAPI translates a plain name; a value it does not know is passed on as is.
func toAPI(names map[string]string, value string) string {
	if api, ok := names[value]; ok {
		return api
	}
	return value
}

// fromAPI is the reverse of toAPI.
func fromAPI(names map[string]string, value string) string {
	for plain, api := range names {
		if api == value {
			return plain
		}
	}
	return value
}
