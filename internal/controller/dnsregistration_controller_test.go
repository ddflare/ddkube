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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
	"github.com/ddflare/ddkube/internal/dnsmanager"
)

type fakeDNSManager struct {
	resolvedAddress string
	lookupErr       error
	resolvedFQDN    string
	updateCalls     int
}

func (m *fakeDNSManager) Resolve(fqdn string) (string, error) {
	m.resolvedFQDN = fqdn
	return m.resolvedAddress, m.lookupErr
}

func (m *fakeDNSManager) Update(_, _ string) error {
	m.updateCalls++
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
		expectedUpdateCalls    = 0
	)

	registrationFixture := &ddkubev1alpha1.DNSRegistration{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-resource",
			Namespace:  "default",
			Generation: 3,
		},
		Spec: ddkubev1alpha1.DNSRegistrationSpec{
			FQDN:     "test.example.com",
			Address:  desiredAddress,
			Provider: ddkubev1alpha1.DNSProvider{Type: ddkubev1alpha1.DNSProviderConfigMap},
		},
	}
	request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(registrationFixture)}
	expectedFQDN := registrationFixture.Spec.FQDN
	expectedObservedGeneration := registrationFixture.Generation
	lookupFailure := errors.New("could not read ConfigMap")

	newReconciler := func(registration *ddkubev1alpha1.DNSRegistration, manager dnsmanager.Manager) *DNSRegistrationReconciler {
		kubeClient := fake.NewClientBuilder().
			WithScheme(k8sClient.Scheme()).
			WithStatusSubresource(registration).
			WithObjects(registration).
			Build()
		return &DNSRegistrationReconciler{
			Client: kubeClient,
			NewDNSManager: func(context.Context, *ddkubev1alpha1.DNSRegistration) (dnsmanager.Manager, error) {
				return manager, nil
			},
		}
	}

	type lookupInput struct {
		desiredAddress      string
		address             string
		err                 error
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

	DescribeTable("reports a static IPv4 observation without writing to the provider",
		func(input lookupInput, expected observation) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.Address = input.desiredAddress
			registration.Status.LastResolvedAddress = input.lastResolvedAddress
			manager := &fakeDNSManager{
				resolvedAddress: input.address,
				lookupErr:       input.err,
			}
			reconciler := newReconciler(registration, manager)

			_, err := reconciler.Reconcile(ctx, request)

			Expect(err).NotTo(HaveOccurred())
			Expect(manager.resolvedFQDN).To(Equal(expectedFQDN))
			Expect(manager.updateCalls).To(Equal(expectedUpdateCalls))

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
			lookupInput{desiredAddress: desiredAddress, address: desiredAddress},
			matchingObservation),
		Entry("when the desired address has leading zeros",
			lookupInput{desiredAddress: paddedAddress, address: desiredAddress},
			matchingObservation),
		Entry("when the observed address has leading zeros",
			lookupInput{desiredAddress: desiredAddress, address: paddedAddress},
			matchingObservation),
		Entry("when the desired address is IPv4-mapped",
			lookupInput{desiredAddress: mappedAddress, address: desiredAddress},
			matchingObservation),
		Entry("when the observed address is IPv4-mapped",
			lookupInput{desiredAddress: desiredAddress, address: mappedAddress},
			matchingObservation),
		Entry("when the address differs",
			lookupInput{desiredAddress: desiredAddress, address: driftedAddress},
			observation{lastResolvedAddress: driftedAddress, ready: metav1.ConditionFalse, reason: expectedMismatchReason}),
		Entry("when the lookup fails and returns an address",
			lookupInput{desiredAddress: desiredAddress, address: desiredAddress, err: lookupFailure, lastResolvedAddress: previousAddress},
			observation{lastResolvedAddress: previousAddress, ready: metav1.ConditionUnknown, reason: "LookupFailed"}),
		Entry("when the record is missing",
			lookupInput{desiredAddress: desiredAddress, lastResolvedAddress: previousAddress},
			observation{lastResolvedAddress: previousAddress, ready: metav1.ConditionFalse, reason: expectedMismatchReason}),
		Entry("when the record does not contain an IPv4 address",
			lookupInput{desiredAddress: desiredAddress, address: "2001:db8::192.0.2.10", lastResolvedAddress: previousAddress},
			observation{lastResolvedAddress: previousAddress, ready: metav1.ConditionFalse, reason: expectedMismatchReason}),
	)

	Context("when the observation is already recorded", func() {
		var (
			reconciler      *DNSRegistrationReconciler
			expectedVersion string
		)

		BeforeEach(func() {
			reconciler = newReconciler(registrationFixture.DeepCopy(), &fakeDNSManager{resolvedAddress: desiredAddress})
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
		func(interval *metav1.Duration, lookupErr error, expectedDelay time.Duration) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.PollInterval = interval
			manager := &fakeDNSManager{
				resolvedAddress: desiredAddress,
				lookupErr:       lookupErr,
			}
			reconciler := newReconciler(registration, manager)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(expectedDelay))
		},
		Entry("after a match with a poll interval", configuredPoll, nil, pollDelay),
		Entry("after a match without a poll interval", (*metav1.Duration)(nil), nil, noPollDelay),
		Entry("after a failed lookup with a poll interval", configuredPoll, lookupFailure, pollDelay),
	)
})
