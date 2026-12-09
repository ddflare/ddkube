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
	"context"
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
	"github.com/ddflare/ddkube/internal/dnsmanager"
)

var _ = Describe("ConfigMap DNS manager", func() {
	const (
		fqdn           = "test.example.com"
		address        = "192.0.2.10"
		previousIP     = "192.0.2.20"
		addressKey     = "address"
		fqdnKey        = "fqdn"
		ownershipError = "is not controlled by this DNSRegistration"
	)

	registrationFixture := &ddkubev1alpha1.DNSRegistration{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: "configmap-manager-",
			Namespace:    "default",
		},
		Spec: ddkubev1alpha1.DNSRegistrationSpec{
			FQDN:     fqdn,
			Provider: ddkubev1alpha1.DNSProvider{Type: ddkubev1alpha1.DNSProviderConfigMap},
		},
	}

	var (
		manager           dnsmanager.Manager
		registration      *ddkubev1alpha1.DNSRegistration
		recordKey         client.ObjectKey
		registrationOwner metav1.OwnerReference
	)

	BeforeEach(func() {
		registration = registrationFixture.DeepCopy()
		Expect(k8sClient.Create(ctx, registration)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, registration)

		recordKey = client.ObjectKeyFromObject(registration)
		registrationOwner = *metav1.NewControllerRef(registration, ddkubev1alpha1.SchemeGroupVersion.WithKind("DNSRegistration"))
		manager = dnsmanager.NewConfigMap(ctx, k8sClient, k8sClient, registration)
	})

	createConfigMap := func(data map[string]string, owners ...metav1.OwnerReference) *corev1.ConfigMap {
		record := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:            recordKey.Name,
				Namespace:       recordKey.Namespace,
				OwnerReferences: owners,
			},
			Data: data,
		}
		Expect(k8sClient.Create(ctx, record)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, record)
		return record
	}

	DescribeTable("resolves the address",
		func(data map[string]string, expectedAddress string) {
			if data != nil {
				createConfigMap(data, registrationOwner)
			}

			actualAddress, err := manager.Resolve(fqdn)
			Expect(err).NotTo(HaveOccurred())
			Expect(actualAddress).To(Equal(expectedAddress))
		},
		Entry("from an owned ConfigMap", map[string]string{addressKey: address}, address),
		Entry("when the ConfigMap is missing", nil, ""),
		Entry("when the owned ConfigMap has no address", map[string]string{}, ""),
	)

	Context("with a same-name ConfigMap without an owner", func() {
		data := map[string]string{addressKey: address}
		expectedError := MatchError(ContainSubstring(ownershipError))
		const expectedAddress = ""

		BeforeEach(func() {
			createConfigMap(data)
		})

		It("refuses to resolve the record", func() {
			actualAddress, err := manager.Resolve(fqdn)

			Expect(err).To(expectedError)
			Expect(actualAddress).To(Equal(expectedAddress))
		})
	})

	Context("with no ConfigMap", func() {
		expectedData := map[string]string{addressKey: address, fqdnKey: fqdn}

		It("creates an owned ConfigMap for the record", func() {
			Expect(manager.Update(fqdn, address)).To(Succeed())
			record := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, recordKey, record)).To(Succeed())
			DeferCleanup(k8sClient.Delete, ctx, record)

			Expect(record.OwnerReferences).To(ConsistOf(registrationOwner))
			Expect(record.Data).To(Equal(expectedData))
		})
	})

	Context("with a different address in the owned ConfigMap", func() {
		const otherKey, otherValue = "note", "keep this"
		data := map[string]string{addressKey: previousIP, fqdnKey: fqdn, otherKey: otherValue}
		expectedData := map[string]string{addressKey: address, fqdnKey: fqdn, otherKey: otherValue}

		BeforeEach(func() {
			createConfigMap(data, registrationOwner)
		})

		It("updates the record while preserving other data", func() {
			Expect(manager.Update(fqdn, address)).To(Succeed())

			record := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, recordKey, record)).To(Succeed())
			Expect(record.Data).To(Equal(expectedData))
		})
	})

	Context("with the desired record already stored", func() {
		data := map[string]string{addressKey: address, fqdnKey: fqdn}
		var expectedVersion string

		BeforeEach(func() {
			expectedVersion = createConfigMap(data, registrationOwner).ResourceVersion
		})

		It("keeps the ConfigMap resource version", func() {
			Expect(manager.Update(fqdn, address)).To(Succeed())

			current := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, recordKey, current)).To(Succeed())
			Expect(current.ResourceVersion).To(Equal(expectedVersion))
		})
	})

	Context("with a ConfigMap controlled by a previous registration with the same name", func() {
		const previousOwnerUID = "previous-registration"
		data := map[string]string{addressKey: previousIP, fqdnKey: fqdn}
		expectedError := MatchError(ContainSubstring(ownershipError))
		expectedData := map[string]string{addressKey: previousIP, fqdnKey: fqdn}

		BeforeEach(func() {
			previousOwner := registrationOwner
			previousOwner.UID = previousOwnerUID
			createConfigMap(data, previousOwner)
		})

		It("refuses to update the record", func() {
			err := manager.Update(fqdn, address)

			Expect(err).To(expectedError)
			record := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, recordKey, record)).To(Succeed())
			Expect(record.Data).To(Equal(expectedData))
		})
	})

	Context("with a writer that cannot read ConfigMaps", func() {
		data := map[string]string{addressKey: previousIP, fqdnKey: fqdn}
		expectedData := map[string]string{addressKey: address, fqdnKey: fqdn}

		BeforeEach(func() {
			createConfigMap(data, registrationOwner)
			watchClient, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
			Expect(err).NotTo(HaveOccurred())
			writer := interceptor.NewClient(watchClient, interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return errors.New("the writer must not read ConfigMap records")
				},
			})
			manager = dnsmanager.NewConfigMap(ctx, k8sClient, writer, registration)
		})

		It("reads the record through the reader", func() {
			actualAddress, err := manager.Resolve(fqdn)

			Expect(err).NotTo(HaveOccurred())
			Expect(actualAddress).To(Equal(previousIP))
		})

		It("updates the record after reading it through the reader", func() {
			Expect(manager.Update(fqdn, address)).To(Succeed())

			record := &corev1.ConfigMap{}
			Expect(k8sClient.Get(ctx, recordKey, record)).To(Succeed())
			Expect(record.Data).To(Equal(expectedData))
		})
	})
})
