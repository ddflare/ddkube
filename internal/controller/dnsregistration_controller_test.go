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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

type fakeDNSManager struct {
	resolvedAddress string
	lookupErr       error
	resolvedFQDN    string
}

func (m *fakeDNSManager) Resolve(fqdn string) (string, error) {
	m.resolvedFQDN = fqdn
	return m.resolvedAddress, m.lookupErr
}

func (m *fakeDNSManager) Update(_, _ string) error {
	return nil
}

var _ = Describe("DNSRegistration Controller", func() {
	const (
		desiredAddress         = "192.0.2.10"
		driftedAddress         = "192.0.2.20"
		previousAddress        = "192.0.2.30"
		paddedAddress          = "192.000.002.010"
		mappedAddress          = "::ffff:192.0.2.10"
		expectedMismatchReason = "AddressMismatch"
		recordVersion          = "1"
	)

	registrationFixture := &ddkubev1alpha1.DNSRegistration{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-resource",
			Namespace:  "default",
			UID:        "registration-uid",
			Generation: 3,
		},
		Spec: ddkubev1alpha1.DNSRegistrationSpec{
			FQDN:     "test.example.com",
			Address:  desiredAddress,
			Provider: ddkubev1alpha1.DNSProvider{Type: ddkubev1alpha1.DNSProviderConfigMap},
		},
	}
	configMapFixture := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:            registrationFixture.Name,
			Namespace:       registrationFixture.Namespace,
			ResourceVersion: recordVersion,
			OwnerReferences: []metav1.OwnerReference{
				*metav1.NewControllerRef(registrationFixture, ddkubev1alpha1.SchemeGroupVersion.WithKind("DNSRegistration")),
			},
		},
		Data: map[string]string{
			"address": desiredAddress,
		},
	}
	configMapWithAddress := func(address string) *corev1.ConfigMap {
		record := configMapFixture.DeepCopy()
		record.Data["address"] = address
		return record
	}
	driftedConfigMap := configMapWithAddress(driftedAddress)
	unownedConfigMap := configMapFixture.DeepCopy()
	unownedConfigMap.OwnerReferences = nil
	request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(registrationFixture)}
	expectedFQDN := registrationFixture.Spec.FQDN
	expectedObservedGeneration := registrationFixture.Generation
	lookupFailure := errors.New("could not read ConfigMap")
	failedLookupFixture := fakeDNSManager{
		resolvedAddress: desiredAddress,
		lookupErr:       lookupFailure,
	}

	newReconciler := func(registration *ddkubev1alpha1.DNSRegistration, record *corev1.ConfigMap) *DNSRegistrationReconciler {
		builder := fake.NewClientBuilder().
			WithScheme(k8sClient.Scheme()).
			WithStatusSubresource(registration).
			WithObjects(registration)
		if record != nil {
			builder.WithObjects(record.DeepCopy())
		}
		return &DNSRegistrationReconciler{
			Client: builder.Build(),
		}
	}

	DescribeTable("selects the manager from the registration's provider type",
		func(providerType ddkubev1alpha1.DNSProviderType, expectedAddress string) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.Provider.Type = providerType
			reconciler := newReconciler(registration, configMapFixture)

			_, err := reconciler.Reconcile(ctx, request)

			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.LastResolvedAddress).To(Equal(expectedAddress))
		},
		Entry("when the provider is ConfigMap", ddkubev1alpha1.DNSProviderConfigMap, desiredAddress),
		Entry("when the provider is unsupported", ddkubev1alpha1.DNSProviderCloudflare, ""),
	)

	type lookupInput struct {
		desiredAddress      string
		record              *corev1.ConfigMap
		lastResolvedAddress string
	}

	type observation struct {
		lastResolvedAddress string
		ready               metav1.ConditionStatus
		reason              string
	}

	matchingObservation := observation{
		lastResolvedAddress: desiredAddress,
		ready:               metav1.ConditionTrue,
		reason:              "AddressMatches",
	}

	DescribeTable("reports a static IPv4 observation",
		func(input lookupInput, expected observation) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.Address = input.desiredAddress
			registration.Status.LastResolvedAddress = input.lastResolvedAddress
			reconciler := newReconciler(registration, input.record)

			_, err := reconciler.Reconcile(ctx, request)

			Expect(err).NotTo(HaveOccurred())

			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.LastResolvedAddress).To(Equal(expected.lastResolvedAddress))
			ready := meta.FindStatusCondition(current.Status.Conditions, "Ready")
			Expect(ready).NotTo(BeNil())
			Expect(ready.Status).To(Equal(expected.ready))
			Expect(ready.Reason).To(Equal(expected.reason))
			Expect(ready.ObservedGeneration).To(Equal(expectedObservedGeneration))
		},
		Entry("when the address matches",
			lookupInput{
				desiredAddress: desiredAddress,
				record:         configMapFixture,
			},
			matchingObservation),
		Entry("when the desired address has leading zeros",
			lookupInput{
				desiredAddress: paddedAddress,
				record:         configMapFixture,
			},
			matchingObservation),
		Entry("when the observed address has leading zeros",
			lookupInput{
				desiredAddress: desiredAddress,
				record:         configMapWithAddress(paddedAddress),
			},
			matchingObservation),
		Entry("when the desired address is IPv4-mapped",
			lookupInput{
				desiredAddress: mappedAddress,
				record:         configMapFixture,
			},
			matchingObservation),
		Entry("when the observed address is IPv4-mapped",
			lookupInput{
				desiredAddress: desiredAddress,
				record:         configMapWithAddress(mappedAddress),
			},
			matchingObservation),
		Entry("when the address differs",
			lookupInput{
				desiredAddress: desiredAddress,
				record:         driftedConfigMap,
			},
			observation{
				lastResolvedAddress: driftedAddress,
				ready:               metav1.ConditionFalse,
				reason:              expectedMismatchReason,
			}),
		Entry("when the ConfigMap has no controller owner",
			lookupInput{
				desiredAddress:      desiredAddress,
				record:              unownedConfigMap,
				lastResolvedAddress: previousAddress,
			},
			observation{
				lastResolvedAddress: previousAddress,
				ready:               metav1.ConditionUnknown,
				reason:              "LookupFailed",
			}),
		Entry("when the record is missing",
			lookupInput{
				desiredAddress:      desiredAddress,
				lastResolvedAddress: previousAddress,
			},
			observation{
				lastResolvedAddress: previousAddress,
				ready:               metav1.ConditionFalse,
				reason:              expectedMismatchReason,
			}),
		Entry("when the record does not contain an IPv4 address",
			lookupInput{
				desiredAddress:      desiredAddress,
				record:              configMapWithAddress("2001:db8::192.0.2.10"),
				lastResolvedAddress: previousAddress,
			},
			observation{
				lastResolvedAddress: previousAddress,
				ready:               metav1.ConditionFalse,
				reason:              expectedMismatchReason,
			}),
	)

	It("keeps the ConfigMap resource version when the observed address differs", func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), driftedConfigMap)

		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		current := &corev1.ConfigMap{}
		Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
		Expect(current.ResourceVersion).To(Equal(recordVersion))
	})

	It("discards an IPv4 address returned alongside a lookup error", func() {
		manager := failedLookupFixture
		address, err := resolveIPv4(&manager, expectedFQDN)
		Expect(err).To(MatchError(lookupFailure))
		Expect(address).To(BeNil())
		Expect(manager.resolvedFQDN).To(Equal(expectedFQDN))
	})

	Context("when the observation is already recorded", func() {
		var (
			reconciler      *DNSRegistrationReconciler
			expectedVersion string
		)

		BeforeEach(func() {
			reconciler = newReconciler(registrationFixture.DeepCopy(), configMapFixture)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())

			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			expectedVersion = current.ResourceVersion
		})

		It("keeps the registration resource version", func() {
			_, err := reconciler.Reconcile(ctx, request)

			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.ResourceVersion).To(Equal(expectedVersion))
		})
	})

	const (
		pollDelay                 = 5 * time.Minute
		noPollDelay time.Duration = 0
	)
	configuredPoll := &metav1.Duration{
		Duration: pollDelay,
	}
	DescribeTable("schedules the next check when status is already recorded",
		func(interval *metav1.Duration, record *corev1.ConfigMap, expectedDelay time.Duration) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.PollInterval = interval
			reconciler := newReconciler(registration, record)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(expectedDelay))
		},
		Entry("after a match with a poll interval", configuredPoll, configMapFixture, pollDelay),
		Entry("after a match without a poll interval", (*metav1.Duration)(nil), configMapFixture, noPollDelay),
		Entry("after a failed lookup with a poll interval", configuredPoll, unownedConfigMap, pollDelay),
	)
})
