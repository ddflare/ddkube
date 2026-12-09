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
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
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

type publicIPRoundTrip func(*http.Request) (*http.Response, error)

var publicIPStub atomic.Pointer[publicIPRoundTrip]

type publicIPTransport struct {
	fallback http.RoundTripper
}

func init() {
	// Install the test transport before the suite starts concurrent HTTP clients.
	fallback := http.DefaultClient.Transport
	if fallback == nil {
		fallback = http.DefaultTransport
	}
	http.DefaultClient.Transport = publicIPTransport{fallback: fallback}
}

func (transport publicIPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() != "api.ipify.org" {
		return transport.fallback.RoundTrip(req)
	}
	stub := publicIPStub.Load()
	if stub == nil {
		return nil, errors.New("unexpected public IPv4 discovery in test")
	}
	return (*stub)(req)
}

// stubPublicIPRequest intercepts the lookup for the current serial spec.
func stubPublicIPRequest(roundTrip publicIPRoundTrip) {
	publicIPStub.Store(&roundTrip)
	DeferCleanup(func() { publicIPStub.Store(nil) })
}

func stubPublicIPLookup(body string, err error) *atomic.Int32 {
	calls := new(atomic.Int32)
	stubPublicIPRequest(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		if err != nil {
			return nil, err
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	return calls
}

var _ = Describe("DNSRegistration Controller", func() {
	const (
		desiredAddress         = "192.0.2.10"
		driftedAddress         = "192.0.2.20"
		previousAddress        = "192.0.2.30"
		paddedAddress          = "192.000.002.010"
		publicIPResponseBody   = paddedAddress + "\n"
		mappedAddress          = "::ffff:192.0.2.10"
		expectedMismatchReason = "AddressMismatch"
		recordVersion          = "1"
		fixtureCooldown        = 5 * time.Minute
	)

	registrationFixture := &ddkubev1alpha1.DNSRegistration{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "test-resource",
			Namespace:  "default",
			UID:        "registration-uid",
			Generation: 3,
		},
		Spec: ddkubev1alpha1.DNSRegistrationSpec{
			FQDN:           "test.example.com",
			Address:        desiredAddress,
			Provider:       ddkubev1alpha1.DNSProvider{Type: ddkubev1alpha1.DNSProviderConfigMap},
			UpdateCooldown: &metav1.Duration{Duration: fixtureCooldown},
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
	newReconciler := func(registration *ddkubev1alpha1.DNSRegistration, record *corev1.ConfigMap, hooks ...interceptor.Funcs) *DNSRegistrationReconciler {
		builder := fake.NewClientBuilder().
			WithScheme(k8sClient.Scheme()).
			WithStatusSubresource(registration).
			WithObjects(registration)
		if record != nil {
			builder.WithObjects(record.DeepCopy())
		}
		if len(hooks) > 0 {
			builder.WithInterceptorFuncs(hooks[0])
		}
		kubeClient := builder.Build()
		return &DNSRegistrationReconciler{
			Client:    kubeClient,
			APIReader: kubeClient,
		}
	}

	It("selects the ConfigMap manager for a ConfigMap provider", func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), configMapFixture)

		_, err := reconciler.Reconcile(ctx, request)

		Expect(err).NotTo(HaveOccurred())
		current := &ddkubev1alpha1.DNSRegistration{}
		Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
		Expect(current.Status.LastResolvedAddress).To(Equal(desiredAddress))
	})

	unsupportedProviderFixture := registrationFixture.DeepCopy()
	unsupportedProviderFixture.Spec.Provider.Type = "DynDNS"
	expectedUnsupportedProviderCondition := And(
		HaveField("Status", metav1.ConditionFalse),
		HaveField("Reason", ddkubev1alpha1.DNSRegistrationReasonProviderConfigurationError),
		HaveField("Message", "Select a supported spec.provider.type"),
	)
	It("reports a configuration error for an unsupported provider type", func() {
		reconciler := newReconciler(unsupportedProviderFixture.DeepCopy(), nil)

		_, err := reconciler.Reconcile(ctx, request)

		Expect(err).NotTo(HaveOccurred())
		current := &ddkubev1alpha1.DNSRegistration{}
		Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
		Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(expectedUnsupportedProviderCondition)
	})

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

	It("keeps the ConfigMap resource version when the observed address matches", func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), configMapFixture)

		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		current := &corev1.ConfigMap{}
		Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
		Expect(current.ResourceVersion).To(Equal(recordVersion))
	})

	It("discards an IPv4 address returned alongside a lookup error", func() {
		manager := failedLookupFixture
		address, err := resolveObservedIPv4(&manager, expectedFQDN)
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
		pollDelay                           = 2 * time.Minute
		defaultPollDelay                    = 5 * time.Minute
		noPollDelay           time.Duration = 0
		noPublicIPLookupCalls int32         = 0
	)
	configuredPoll := &metav1.Duration{
		Duration: pollDelay,
	}
	DescribeTable("DNS requeue delays on a second reconcile with unchanged status", Serial,
		func(address string, interval *metav1.Duration, record *corev1.ConfigMap, expectedDelay time.Duration) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.Address = address
			registration.Spec.PollInterval = interval
			reconciler := newReconciler(registration, record)
			stubPublicIPLookup(publicIPResponseBody, nil)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())

			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(expectedDelay))
		},
		Entry("uses spec.pollInterval when DNS matches the static address", desiredAddress, configuredPoll, configMapFixture, pollDelay),
		Entry("skips a timed requeue when DNS matches the static address and spec.pollInterval is omitted",
			desiredAddress, (*metav1.Duration)(nil), configMapFixture, noPollDelay),
		Entry("uses spec.pollInterval after a failed DNS lookup for a static registration", desiredAddress, configuredPoll, unownedConfigMap, pollDelay),
		Entry("uses spec.pollInterval when DNS matches the discovered public IPv4", "", configuredPoll, configMapFixture, pollDelay),
		Entry("requeues after 5m when DNS matches the discovered public IPv4 and spec.pollInterval is omitted",
			"", (*metav1.Duration)(nil), configMapFixture, defaultPollDelay),
	)

	It("skips public IPv4 discovery when spec.address is set", Serial, func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), configMapFixture)
		calls := stubPublicIPLookup(driftedAddress, nil)

		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(calls.Load()).To(Equal(noPublicIPLookupCalls))
	})

	It("retries after 5m when the first DNS lookup fails for a static registration without spec.pollInterval", func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), unownedConfigMap)
		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(Equal(defaultPollDelay))
	})

	It("creates the missing DNS record with the discovered public IPv4 when spec.address is omitted", Serial, func() {
		registration := registrationFixture.DeepCopy()
		registration.Spec.Address = ""
		reconciler := newReconciler(registration, nil)
		stubPublicIPLookup(publicIPResponseBody, nil)

		_, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		currentRecord := &corev1.ConfigMap{}
		Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
		Expect(currentRecord.Data["address"]).To(Equal(desiredAddress))
	})

	configuredLongCooldown := &metav1.Duration{Duration: 15 * time.Minute}
	DescribeTable("persists the reservation and cooldown before creating the ConfigMap",
		func(cooldown *metav1.Duration, expectedCooldown time.Duration) {
			registration := registrationFixture.DeepCopy()
			registration.Spec.UpdateCooldown = cooldown
			reconciler := newReconciler(registration, nil, interceptor.Funcs{
				Create: func(ctx context.Context, c client.WithWatch, record client.Object, opts ...client.CreateOption) error {
					current := &ddkubev1alpha1.DNSRegistration{}
					Expect(c.Get(ctx, request.NamespacedName, current)).To(Succeed())
					Expect(current.Status.PendingUpdate).NotTo(BeNil())
					Expect(current.Status.PendingUpdate.Address).To(Equal(desiredAddress))
					Expect(current.Status.PendingUpdate.AttemptedAt.IsZero()).To(BeFalse())
					Expect(current.Status.UpdateCooldownUntil).NotTo(BeNil())
					Expect(current.Status.UpdateCooldownUntil.Sub(current.Status.PendingUpdate.AttemptedAt.Time)).To(Equal(expectedCooldown))
					return c.Create(ctx, record, opts...)
				},
			})
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			current := &corev1.ConfigMap{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Data["address"]).To(Equal(desiredAddress))
		},
		Entry("with a configured cooldown", configuredLongCooldown, configuredLongCooldown.Duration),
		Entry("with a fractional cooldown", &metav1.Duration{Duration: fixtureCooldown + 500*time.Millisecond}, fixtureCooldown),
	)

	const missingCooldownError = "spec.updateCooldown is missing"
	It("leaves the record untouched when the API has not supplied a cooldown", func() {
		registration := registrationFixture.DeepCopy()
		registration.Spec.UpdateCooldown = nil
		reconciler := newReconciler(registration, nil)

		_, err := reconciler.Reconcile(ctx, request)

		Expect(err).To(MatchError(missingCooldownError))
		current := &corev1.ConfigMap{}
		Expect(apierrors.IsNotFound(reconciler.Get(ctx, request.NamespacedName, current))).To(BeTrue())
	})

	competingUpdate := &ddkubev1alpha1.PendingUpdate{
		Address:     desiredAddress,
		AttemptedAt: metav1.NewTime(time.Unix(60, 0).UTC()),
	}
	competingDeadline := metav1.NewTime(competingUpdate.AttemptedAt.Add(fixtureCooldown))
	expiredUpdate := &ddkubev1alpha1.PendingUpdate{
		Address:     desiredAddress,
		AttemptedAt: metav1.NewTime(time.Unix(0, 0).UTC()),
	}
	expiredDeadline := metav1.NewTime(expiredUpdate.AttemptedAt.Add(fixtureCooldown))
	competingReservation := interceptor.Funcs{
		SubResourceUpdate: func(ctx context.Context, c client.Client, subResource string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
			latest := &ddkubev1alpha1.DNSRegistration{}
			Expect(c.Get(ctx, request.NamespacedName, latest)).To(Succeed())
			latest.Status.PendingUpdate = competingUpdate
			latest.Status.UpdateCooldownUntil = &competingDeadline
			Expect(c.Status().Update(ctx, latest)).To(Succeed())
			return c.SubResource(subResource).Update(ctx, obj, opts...)
		},
	}
	reservationTimeout := apierrors.NewTimeoutError("status update timed out", 0)
	timedOutReservation := interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return reservationTimeout
		},
	}
	DescribeTable("leaves the record untouched when the reservation fails",
		func(pending *ddkubev1alpha1.PendingUpdate, deadline *metav1.Time, hooks interceptor.Funcs, expectedError func(error) bool) {
			registration := registrationFixture.DeepCopy()
			registration.Status.PendingUpdate = pending
			registration.Status.UpdateCooldownUntil = deadline
			reconciler := newReconciler(registration, nil, hooks)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).To(Satisfy(expectedError))
			current := &corev1.ConfigMap{}
			Expect(apierrors.IsNotFound(reconciler.Get(ctx, request.NamespacedName, current))).To(BeTrue())
		},
		Entry("when another reconcile reserves the first write", (*ddkubev1alpha1.PendingUpdate)(nil), (*metav1.Time)(nil), competingReservation, apierrors.IsConflict),
		Entry("when another reconcile reserves the retry", expiredUpdate, &expiredDeadline, competingReservation, apierrors.IsConflict),
		Entry("when the status update times out", (*ddkubev1alpha1.PendingUpdate)(nil), (*metav1.Time)(nil), timedOutReservation, apierrors.IsTimeout),
	)

	const (
		expectedFirstCheck       = time.Minute
		expectedFailed           = "UpdateFailed"
		expectedWriteError       = "Could not update the DNS record"
		expectedWriteErrorStatus = metav1.ConditionFalse
	)
	writeTimeout := apierrors.NewTimeoutError("provider error containing a synthetic credential", 0)
	failedConfigMapWrite := interceptor.Funcs{
		Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error {
			return writeTimeout
		},
	}
	It("keeps verification scheduled when the write returns an error", func() {
		reconciler := newReconciler(registrationFixture.DeepCopy(), nil, failedConfigMapWrite)
		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", noPollDelay))
		Expect(result.RequeueAfter).To(BeNumerically("<=", expectedFirstCheck))
		current := &ddkubev1alpha1.DNSRegistration{}
		Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
		Expect(current.Status.PendingUpdate).NotTo(BeNil())
		Expect(current.Status.UpdateCooldownUntil).NotTo(BeNil())
		Expect(current.Status.UpdateCooldownUntil.Sub(current.Status.PendingUpdate.AttemptedAt.Time)).To(Equal(fixtureCooldown))
	})

	failedRegistrationFixture := registrationFixture.DeepCopy()
	failedRegistrationFixture.ObjectMeta = metav1.ObjectMeta{
		GenerateName: "failed-write-",
		Namespace:    registrationFixture.Namespace,
	}
	It("records a provider write failure in status", func() {
		registration := failedRegistrationFixture.DeepCopy()
		Expect(k8sClient.Create(ctx, registration)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, registration)
		key := client.ObjectKeyFromObject(registration)

		watchClient, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		kubeClient := interceptor.NewClient(watchClient, failedConfigMapWrite)
		reconciler := &DNSRegistrationReconciler{Client: kubeClient, APIReader: kubeClient}
		_, err = reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())

		current := &ddkubev1alpha1.DNSRegistration{}
		Expect(k8sClient.Get(ctx, key, current)).To(Succeed())
		Expect(current.Status.PendingUpdate).To(HaveField("ErrorMessage", expectedWriteError))
		ready := meta.FindStatusCondition(current.Status.Conditions, "Ready")
		Expect(ready).To(HaveField("Status", expectedWriteErrorStatus))
		Expect(ready).To(HaveField("Reason", expectedFailed))
		Expect(ready).To(HaveField("Message", expectedWriteError))
	})

	Context("with a reserved write", func() {
		const (
			expectedPendingPoll = time.Minute
			verificationAge     = 2 * time.Minute
			pendingReason       = "UpdatePending"
		)
		var (
			registration *ddkubev1alpha1.DNSRegistration
			dueUpdate    *ddkubev1alpha1.PendingUpdate
			deadline     metav1.Time
		)
		BeforeEach(func() {
			attemptedAt := metav1.NewTime(time.Now().Truncate(time.Second).Add(-verificationAge))
			dueUpdate = &ddkubev1alpha1.PendingUpdate{Address: desiredAddress, AttemptedAt: attemptedAt}
			deadline = metav1.NewTime(attemptedAt.Add(fixtureCooldown))
			registration = registrationFixture.DeepCopy()
			registration.Status.PendingUpdate = dueUpdate
			registration.Status.UpdateCooldownUntil = &deadline
		})

		Context("after the provider returned a write error", func() {
			failedWriteCondition := metav1.Condition{
				Type:    "Ready",
				Status:  expectedWriteErrorStatus,
				Reason:  expectedFailed,
				Message: expectedWriteError,
			}
			BeforeEach(func() {
				dueUpdate.ErrorMessage = expectedWriteError
				meta.SetStatusCondition(&registration.Status.Conditions, failedWriteCondition)
			})

			DescribeTable("preserves the write error while reporting the verification result",
				func(record *corev1.ConfigMap, expectedStatus metav1.ConditionStatus, expectedReason string) {
					reconciler := newReconciler(registration, record)
					_, err := reconciler.Reconcile(ctx, request)
					Expect(err).NotTo(HaveOccurred())

					current := &ddkubev1alpha1.DNSRegistration{}
					Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
					Expect(current.Status.PendingUpdate).To(HaveField("ErrorMessage", expectedWriteError))
					ready := meta.FindStatusCondition(current.Status.Conditions, "Ready")
					Expect(ready).To(HaveField("Status", expectedStatus))
					Expect(ready).To(HaveField("Reason", expectedReason))
				},
				Entry("when the lookup shows a different address", driftedConfigMap, metav1.ConditionFalse, pendingReason),
				Entry("when the lookup fails", unownedConfigMap, metav1.ConditionUnknown, "LookupFailed"),
			)

			It("clears the write error when the lookup confirms the address", func() {
				reconciler := newReconciler(registration, configMapFixture)
				_, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())

				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).To(BeNil())
				Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Reason", matchingObservation.reason))
			})
		})

		Context("before the first verification is due", func() {
			BeforeEach(func() {
				attemptedAt := metav1.Now()
				registration.Status.PendingUpdate = &ddkubev1alpha1.PendingUpdate{
					Address:     desiredAddress,
					AttemptedAt: attemptedAt,
				}
				recentDeadline := metav1.NewTime(attemptedAt.Add(fixtureCooldown))
				registration.Status.UpdateCooldownUntil = &recentDeadline
			})

			It("waits before checking the record", func() {
				reconciler := newReconciler(registration, configMapFixture)
				result, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).To(BeNumerically(">", noPollDelay))
				Expect(result.RequeueAfter).To(BeNumerically("<=", expectedFirstCheck))
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).NotTo(BeNil())
				Expect(current.Status.LastResolvedAddress).To(BeEmpty())
			})
		})

		It("clears the reservation when a lookup confirms the address", func() {
			reconciler := newReconciler(registration, configMapFixture)
			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(noPollDelay))
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(BeNil())
			Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", deadline.Time)))
			Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Status", matchingObservation.ready))
		})

		DescribeTable("DNS verification delays while the record differs from the reserved address", Serial,
			func(address string, interval *metav1.Duration, expectedDelay time.Duration) {
				registration.Spec.Address = address
				registration.Spec.PollInterval = interval
				reconciler := newReconciler(registration, driftedConfigMap)
				calls := stubPublicIPLookup(publicIPResponseBody, nil)

				result, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).To(Equal(expectedDelay))
				Expect(calls.Load()).To(Equal(noPublicIPLookupCalls))
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).NotTo(BeNil())
				Expect(current.Status.PendingUpdate.Address).To(Equal(dueUpdate.Address))
				Expect(current.Status.PendingUpdate.AttemptedAt.Time).To(BeTemporally("==", dueUpdate.AttemptedAt.Time))
				currentRecord := &corev1.ConfigMap{}
				Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
				Expect(currentRecord.ResourceVersion).To(Equal(recordVersion))
			},
			Entry("checks again at spec.pollInterval for a static registration", desiredAddress, configuredPoll, pollDelay),
			Entry("checks again after 1m for a static registration without spec.pollInterval", desiredAddress, (*metav1.Duration)(nil), expectedPendingPoll),
			Entry("checks again after 5m for a dynamic registration without spec.pollInterval", "", (*metav1.Duration)(nil), defaultPollDelay),
		)

		Context("after the desired address changes", func() {
			const newDesiredAddress = driftedAddress
			BeforeEach(func() {
				registration.Spec.Address = newDesiredAddress
			})

			It("keeps waiting if the lookup only confirms the new desired address", func() {
				reconciler := newReconciler(registration, driftedConfigMap)
				_, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).To(HaveField("Address", dueUpdate.Address))
				Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Reason", pendingReason))
			})

			It("clears a confirmed reservation and waits for its cooldown before writing the new address", func() {
				reconciler := newReconciler(registration, configMapFixture)
				started := time.Now()
				result, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				Expect(started.Add(result.RequeueAfter)).To(BeTemporally("<=", deadline.Time))
				Expect(time.Now().Add(result.RequeueAfter)).To(BeTemporally(">=", deadline.Time))
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).To(BeNil())
				Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", deadline.Time)))
				Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Reason", expectedMismatchReason))
				currentRecord := &corev1.ConfigMap{}
				Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
				Expect(currentRecord.Data["address"]).To(Equal(desiredAddress))
			})
		})
	})

	Context("after a write has been confirmed", func() {
		const verificationAge = 10 * time.Minute
		shortenedCooldown := &metav1.Duration{Duration: fixtureCooldown}
		var (
			reconciler *DNSRegistrationReconciler
			deadline   metav1.Time
		)
		BeforeEach(func() {
			attemptedAt := metav1.NewTime(time.Now().Truncate(time.Second).Add(-verificationAge))
			deadline = metav1.NewTime(attemptedAt.Add(configuredLongCooldown.Duration))
			registration := registrationFixture.DeepCopy()
			registration.Spec.UpdateCooldown = configuredLongCooldown
			registration.Status.PendingUpdate = &ddkubev1alpha1.PendingUpdate{Address: desiredAddress, AttemptedAt: attemptedAt}
			registration.Status.UpdateCooldownUntil = &deadline
			reconciler = newReconciler(registration, configMapFixture)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())

			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			current.Spec.Address = driftedAddress
			current.Spec.UpdateCooldown = shortenedCooldown
			Expect(reconciler.Update(ctx, current)).To(Succeed())
		})

		It("keeps the saved cooldown in effect after the desired address and cooldown change", func() {
			started := time.Now()
			result, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			Expect(started.Add(result.RequeueAfter)).To(BeTemporally("<=", deadline.Time))
			Expect(time.Now().Add(result.RequeueAfter)).To(BeTemporally(">=", deadline.Time))
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(BeNil())
			Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", deadline.Time)))
			currentRecord := &corev1.ConfigMap{}
			Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
			Expect(currentRecord.Data["address"]).To(Equal(desiredAddress))
		})
	})

	Context("after a reservation's cooldown expires", func() {
		const expectedLookupFailureStatus = metav1.ConditionUnknown
		const expectedDiscoveryFailureReason = "AddressDiscoveryFailed"
		discoveryError := errors.New("request timed out")
		expiredFailedUpdate := expiredUpdate.DeepCopy()
		expiredFailedUpdate.ErrorMessage = expectedWriteError
		var registration *ddkubev1alpha1.DNSRegistration
		BeforeEach(func() {
			registration = registrationFixture.DeepCopy()
			registration.Status.PendingUpdate = expiredUpdate
			registration.Status.UpdateCooldownUntil = &expiredDeadline
		})

		DescribeTable("reserves a write after a fresh lookup finds a discrepancy",
			func(pending *ddkubev1alpha1.PendingUpdate, record *corev1.ConfigMap) {
				registration.Status.PendingUpdate = pending
				registration.Spec.UpdateCooldown = configuredLongCooldown
				reconciler := newReconciler(registration, record)
				_, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).NotTo(BeNil())
				Expect(current.Status.PendingUpdate.AttemptedAt.Time).To(BeTemporally(">", expiredUpdate.AttemptedAt.Time))
				Expect(current.Status.PendingUpdate.ErrorMessage).To(BeEmpty())
				Expect(current.Status.UpdateCooldownUntil).NotTo(BeNil())
				Expect(current.Status.UpdateCooldownUntil.Sub(current.Status.PendingUpdate.AttemptedAt.Time)).To(Equal(configuredLongCooldown.Duration))
				currentRecord := &corev1.ConfigMap{}
				Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
				Expect(currentRecord.Data["address"]).To(Equal(desiredAddress))
			},
			Entry("when the unconfirmed record points to another address", expiredUpdate, driftedConfigMap),
			Entry("when the unconfirmed record is missing", expiredUpdate, (*corev1.ConfigMap)(nil)),
			Entry("when the previous write returned an error", expiredFailedUpdate, driftedConfigMap),
			Entry("when a confirmed record drifts", (*ddkubev1alpha1.PendingUpdate)(nil), driftedConfigMap),
		)

		It("clears the expired reservation if the record matches the new desired address", func() {
			registration.Spec.Address = driftedAddress
			reconciler := newReconciler(registration, driftedConfigMap)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(BeNil())
			Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Status", matchingObservation.ready))
			currentRecord := &corev1.ConfigMap{}
			Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
			Expect(currentRecord.ResourceVersion).To(Equal(recordVersion))
		})

		It("retries the DNS write using the newly discovered public IPv4", Serial, func() {
			registration.Spec.Address = ""
			reconciler := newReconciler(registration, configMapFixture)
			stubPublicIPLookup(driftedAddress, nil)

			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(HaveField("Address", driftedAddress))
			currentRecord := &corev1.ConfigMap{}
			Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
			Expect(currentRecord.Data["address"]).To(Equal(driftedAddress))
		})

		DescribeTable("keeps the pending DNS write when public IPv4 discovery fails", Serial,
			func(body string, discoveryErr error, interval *metav1.Duration, expectedDelay time.Duration) {
				registration.Spec.Address = ""
				registration.Spec.PollInterval = interval
				registration.Status.PendingUpdate = expiredFailedUpdate
				reconciler := newReconciler(registration, driftedConfigMap)
				stubPublicIPLookup(body, discoveryErr)

				result, err := reconciler.Reconcile(ctx, request)
				Expect(err).NotTo(HaveOccurred())
				Expect(result.RequeueAfter).To(Equal(expectedDelay))
				current := &ddkubev1alpha1.DNSRegistration{}
				Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
				Expect(current.Status.PendingUpdate).To(HaveField("Address", expiredFailedUpdate.Address))
				Expect(current.Status.PendingUpdate).To(HaveField("AttemptedAt.Time", BeTemporally("==", expiredFailedUpdate.AttemptedAt.Time)))
				Expect(current.Status.PendingUpdate).To(HaveField("ErrorMessage", expiredFailedUpdate.ErrorMessage))
				Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", expiredDeadline.Time)))
				ready := meta.FindStatusCondition(current.Status.Conditions, "Ready")
				Expect(ready).To(HaveField("Status", metav1.ConditionUnknown))
				Expect(ready).To(HaveField("Reason", expectedDiscoveryFailureReason))
				currentRecord := &corev1.ConfigMap{}
				Expect(reconciler.Get(ctx, request.NamespacedName, currentRecord)).To(Succeed())
				Expect(currentRecord.ResourceVersion).To(Equal(recordVersion))
			},
			Entry("and retries after 5m when the request times out", "", discoveryError, (*metav1.Duration)(nil), defaultPollDelay),
			Entry("and retries at spec.pollInterval when the response contains an IPv6 address", "2001:db8::1", nil, configuredPoll, pollDelay),
			Entry("and retries after 5m when the response body is empty", "", nil, (*metav1.Duration)(nil), defaultPollDelay),
		)

		It("clears the pending write when DNS confirms its address during a public IPv4 lookup failure", Serial, func() {
			registration.Spec.Address = ""
			registration.Status.PendingUpdate = expiredFailedUpdate
			reconciler := newReconciler(registration, configMapFixture)
			stubPublicIPLookup("", discoveryError)

			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(BeNil())
			Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", expiredDeadline.Time)))
		})

		It("preserves the reservation when the verification lookup fails", func() {
			registration.Status.LastResolvedAddress = previousAddress
			reconciler := newReconciler(registration, unownedConfigMap)
			_, err := reconciler.Reconcile(ctx, request)
			Expect(err).NotTo(HaveOccurred())
			current := &ddkubev1alpha1.DNSRegistration{}
			Expect(reconciler.Get(ctx, request.NamespacedName, current)).To(Succeed())
			Expect(current.Status.PendingUpdate).To(HaveField("AttemptedAt.Time", BeTemporally("==", expiredUpdate.AttemptedAt.Time)))
			Expect(current.Status.UpdateCooldownUntil).To(HaveField("Time", BeTemporally("==", expiredDeadline.Time)))
			Expect(current.Status.LastResolvedAddress).To(Equal(previousAddress))
			Expect(meta.FindStatusCondition(current.Status.Conditions, "Ready")).To(HaveField("Status", expectedLookupFailureStatus))
		})
	})
})
