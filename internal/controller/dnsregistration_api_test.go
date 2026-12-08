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

package controller

import (
	"errors"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

const (
	providerTypeKey = "type"
	secretNameKey   = "name"
)

var _ = Describe("DNSRegistration admission", func() {
	const (
		specKey              = "spec"
		providerKey          = "provider"
		secretRefKey         = "credentialsSecretRef"
		secretNameField      = "spec.provider.credentialsSecretRef.name"
		qualifiedSecretName  = "apps/ddns-credentials"
		endpointKey          = "endpoint"
		endpointField        = "spec.provider.endpoint"
		pollField            = "spec.pollInterval"
		cooldownField        = "spec.updateCooldown"
		defaultCooldownValue = "5m"
		endpoint             = "https://updates.example.com"
		noIPEndpoint         = "provider-specific-endpoint"
		sampleNamespace      = "default"
	)
	samplesDir := filepath.Join("..", "..", "config", "samples")
	fqdnPath := []string{specKey, "fqdn"}
	addressPath := []string{specKey, "address"}
	pollIntervalPath := []string{specKey, "pollInterval"}
	updateCooldownPath := []string{specKey, "updateCooldown"}
	providerPath := []string{specKey, providerKey}
	providerTypePath := []string{specKey, providerKey, providerTypeKey}
	endpointPath := []string{specKey, providerKey, endpointKey}
	secretRefPath := []string{specKey, providerKey, secretRefKey}
	secretNamePath := []string{specKey, providerKey, secretRefKey, secretNameKey}

	DescribeTable("admits the sample registration", func(filename, expectedProvider string) {
		registration := &unstructured.Unstructured{}

		data, err := os.ReadFile(filepath.Join(samplesDir, filename))
		Expect(err).NotTo(HaveOccurred())
		Expect(yaml.Unmarshal(data, registration)).To(Succeed())
		registration.SetNamespace(sampleNamespace)
		Expect(k8sClient.Create(ctx, registration, client.DryRunAll)).To(Succeed())
		actualProvider, found, err := unstructured.NestedString(registration.Object, providerTypePath...)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(actualProvider).To(Equal(expectedProvider))
	},
		Entry("using ConfigMap", "ddkube_v1alpha1_dnsregistration.yaml", "ConfigMap"),
		Entry("using Cloudflare", "ddkube_v1alpha1_dnsregistration_cloudflare.yaml", "Cloudflare"),
		Entry("using No-IP", "ddkube_v1alpha1_dnsregistration_noip.yaml", string(ddkubev1alpha1.DNSProviderNoIP)),
	)

	DescribeTable("admits a registration with an endpoint", func(provider map[string]any, expectedEndpoint string) {
		registration := newRegistrationForAdmission()

		setRegistrationField(registration, providerPath, provider)
		Expect(k8sClient.Create(ctx, registration, client.DryRunAll)).To(Succeed())
		actualEndpoint, found, err := unstructured.NestedString(registration.Object, endpointPath...)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(actualEndpoint).To(Equal(expectedEndpoint))
	},
		Entry("using Dyn with credentials", map[string]any{
			providerTypeKey: "Dyn",
			secretRefKey:    map[string]any{secretNameKey: "dyn-credentials"},
			endpointKey:     endpoint,
		}, endpoint),
		Entry("using No-IP with credentials", map[string]any{
			providerTypeKey: "NoIP",
			secretRefKey:    map[string]any{secretNameKey: "noip-credentials"},
			endpointKey:     noIPEndpoint,
		}, noIPEndpoint),
		Entry("using ConfigMap without credentials", map[string]any{
			providerTypeKey: "ConfigMap",
			endpointKey:     endpoint,
		}, endpoint),
	)

	DescribeTable("rejects an invalid registration on create", func(path []string, value any, expectedField string) {
		registration := newRegistrationForAdmission()

		setRegistrationField(registration, path, value)
		err := k8sClient.Create(ctx, registration, client.DryRunAll)
		expectInvalidRegistrationField(err, expectedField)
	},
		Entry("without a hostname", fqdnPath, nil, "spec.fqdn"),
		Entry("with an empty hostname", fqdnPath, "", "spec.fqdn"),
		Entry("without a provider", providerPath, nil, "spec.provider"),
		Entry("without a provider type", providerTypePath, nil, "spec.provider.type"),
		Entry("with an unsupported provider", providerTypePath, "DynDNS", "spec.provider.type"),
		Entry("without a DDNS credential reference", secretRefPath, nil, "spec.provider.credentialsSecretRef"),
		Entry("without the Secret name", secretNamePath, nil, secretNameField),
		Entry("with an empty Secret name", secretNamePath, "", secretNameField),
		Entry("with a namespace-qualified Secret name", secretNamePath, qualifiedSecretName, secretNameField),
		Entry("with uppercase letters in the Secret name", secretNamePath, "DDNS-credentials", secretNameField),
		Entry("with an IPv6 address", addressPath, "2001:db8::1", "spec.address"),
		Entry("with an out-of-range IPv4 address", addressPath, "192.0.2.256", "spec.address"),
		Entry("with an explicitly empty address", addressPath, "", "spec.address"),
		Entry("with a poll interval below one minute", pollIntervalPath, "59s", pollField),
		Entry("with a malformed poll interval", pollIntervalPath, "soon", pollField),
		Entry("with an update cooldown below five minutes", updateCooldownPath, "4m59s", cooldownField),
		Entry("with a malformed update cooldown", updateCooldownPath, "soon", cooldownField),
	)

	It("defaults the update cooldown to five minutes", func() {
		registration := newRegistrationForAdmission()
		Expect(k8sClient.Create(ctx, registration, client.DryRunAll)).To(Succeed())
		actualCooldown, found, err := unstructured.NestedString(registration.Object, updateCooldownPath...)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(actualCooldown).To(Equal(defaultCooldownValue))
	})

	DescribeTable("rejects invalid registration updates", func(path []string, initialValue, updatedValue any, expectedField string) {
		registration := newRegistrationForAdmission()
		setRegistrationField(registration, path, initialValue)
		Expect(k8sClient.Create(ctx, registration)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, registration)

		setRegistrationField(registration, path, updatedValue)
		err := k8sClient.Update(ctx, registration, client.DryRunAll)
		expectInvalidRegistrationField(err, expectedField)
	},
		Entry("changing the hostname", fqdnPath, "home.example.com", "other.example.com", "spec.fqdn"),
		Entry("changing the provider", providerTypePath, "Cloudflare", "Dyn", "spec.provider.type"),
		Entry("setting a previously omitted endpoint", endpointPath, nil, endpoint, endpointField),
		Entry("changing an endpoint", endpointPath, endpoint, "https://other.example.com", endpointField),
		Entry("removing an endpoint", endpointPath, endpoint, nil, endpointField),
		Entry("setting a namespace-qualified Secret name", secretNamePath, "old-credentials", qualifiedSecretName, secretNameField),
	)

	DescribeTable("allows edits to registration settings", func(path []string, initialValue, updatedValue, expectedValue any) {
		registration := newRegistrationForAdmission()
		setRegistrationField(registration, path, initialValue)
		Expect(k8sClient.Create(ctx, registration)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, registration)

		setRegistrationField(registration, path, updatedValue)
		Expect(k8sClient.Update(ctx, registration, client.DryRunAll)).To(Succeed())
		actualValue, found, err := unstructured.NestedFieldNoCopy(registration.Object, path...)
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(actualValue).To(Equal(expectedValue))
	},
		Entry("changing the static address", addressPath, "192.0.2.10", "192.0.2.20", "192.0.2.20"),
		Entry("setting the poll interval to one minute", pollIntervalPath, "5m", "1m", "1m"),
		Entry("setting the update cooldown to five minutes", updateCooldownPath, "10m", defaultCooldownValue, defaultCooldownValue),
		Entry("changing the Secret name", secretNamePath, "old-credentials", "ddns.credentials", "ddns.credentials"),
	)
})

func newRegistrationForAdmission() *unstructured.Unstructured {
	registration := &unstructured.Unstructured{Object: map[string]any{
		"spec": map[string]any{
			"fqdn": "admission.example.com",
			"provider": map[string]any{
				providerTypeKey: string(ddkubev1alpha1.DNSProviderCloudflare),
				"credentialsSecretRef": map[string]any{
					secretNameKey: "cloudflare-credentials",
				},
			},
		},
	}}
	registration.SetGroupVersionKind(ddkubev1alpha1.SchemeGroupVersion.WithKind("DNSRegistration"))
	registration.SetNamespace("default")
	registration.SetGenerateName("admission-")
	return registration
}

func setRegistrationField(registration *unstructured.Unstructured, path []string, value any) {
	GinkgoHelper()
	if value == nil {
		unstructured.RemoveNestedField(registration.Object, path...)
		return
	}
	Expect(unstructured.SetNestedField(registration.Object, value, path...)).To(Succeed())
}

func expectInvalidRegistrationField(err error, field string) {
	GinkgoHelper()
	Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected an invalid registration error, got %v", err)
	var statusError *apierrors.StatusError
	Expect(errors.As(err, &statusError)).To(BeTrue())
	Expect(statusError.ErrStatus.Details).NotTo(BeNil())
	Expect(statusError.ErrStatus.Details.Causes).To(ContainElement(HaveField("Field", field)))
}
