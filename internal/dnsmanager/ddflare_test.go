/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package dnsmanager

import (
	"testing"

	"github.com/ddflare/ddflare"
	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

func TestNewDDNSUsesProviderDefaultEndpoint(t *testing.T) {
	const (
		cloudflareToken = "test-api-token"
		dynToken        = "test-user:test-password"
	)
	cases := []struct {
		name     string
		provider ddkubev1alpha1.DNSProviderType
		token    string
		wantURL  string
	}{
		{"Cloudflare", ddkubev1alpha1.DNSProviderCloudflare, cloudflareToken, "https://api.cloudflare.com/client/v4"},
		{"Dyn", ddkubev1alpha1.DNSProviderDyn, dynToken, "https://members.dyndns.org"},
		{"NoIP", ddkubev1alpha1.DNSProviderNoIP, dynToken, "https://dynupdate.no-ip.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager, err := NewDDNS(tc.provider, tc.token)
			if err != nil {
				t.Fatal(err)
			}
			ddns, ok := manager.(*ddflare.DNSManager)
			if !ok {
				t.Fatalf("manager has type %T, want *ddflare.DNSManager", manager)
			}
			// Dyn and No-IP share a client type. Their default endpoints
			// distinguish the providers and catch a swapped mapping.
			if actual := ddns.GetApiEndpoint(); actual != tc.wantURL {
				t.Errorf("endpoint = %q, want %q", actual, tc.wantURL)
			}
		})
	}
}
