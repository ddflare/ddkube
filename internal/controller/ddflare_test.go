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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

var _ = Describe("DDNS provider reconciliation", func() {
	const (
		namespace     = "app"
		secretName    = "ddns-credentials"
		overrideURL   = "https://updates.example.net"
		localIPv4     = "127.0.0.1" // A literal keeps Resolve offline.
		lastAddress   = "192.0.2.10"
		pendingIP     = "192.0.2.20"
		observedGen   = 3
		pollInterval  = 7 * time.Minute
		attemptedUnix = 1_800_000_000
	)
	registrationFixture := &ddkubev1alpha1.DNSRegistration{
		ObjectMeta: metav1.ObjectMeta{Name: "ddns", Namespace: namespace, Generation: observedGen},
		Spec: ddkubev1alpha1.DNSRegistrationSpec{
			FQDN:    localIPv4,
			Address: localIPv4,
			Provider: ddkubev1alpha1.DNSProvider{
				Type:                 ddkubev1alpha1.DNSProviderDyn,
				CredentialsSecretRef: &ddkubev1alpha1.CredentialsSecretReference{Name: secretName},
			},
		},
	}
	secretFixture := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: secretName},
		Data:       map[string][]byte{"token": []byte("test-user:test-password")},
	}
	expectedSecretKey := client.ObjectKeyFromObject(secretFixture)
	request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(registrationFixture)}
	wantConfigFailure := And(
		HaveField("Status", metav1.ConditionFalse),
		HaveField("ObservedGeneration", int64(observedGen)),
		HaveField("Reason", ddkubev1alpha1.DNSRegistrationReasonProviderConfigurationError),
	)
	wantReady := HaveField("Status", metav1.ConditionTrue)
	pending := &ddkubev1alpha1.PendingUpdate{Address: pendingIP, AttemptedAt: metav1.Unix(attemptedUnix, 0)}
	deadline := metav1.NewTime(pending.AttemptedAt.Add(5 * time.Minute))

	var (
		registration *ddkubev1alpha1.DNSRegistration
		secret       *corev1.Secret
		secretReads  []client.ObjectKey
	)
	BeforeEach(func() {
		registration = registrationFixture.DeepCopy()
		secret = secretFixture.DeepCopy()
		secretReads = nil
	})

	newReconciler := func(initialSecret *corev1.Secret) *DNSRegistrationReconciler {
		builder := fake.NewClientBuilder().WithScheme(k8sClient.Scheme()).
			WithStatusSubresource(registration).WithObjects(registration, initialSecret)
		kubeClient := builder.Build()
		secretReader := interceptor.NewClient(kubeClient, interceptor.Funcs{
			Get: func(ctx context.Context, underlying client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				secretReads = append(secretReads, key)
				return underlying.Get(ctx, key, obj, opts...)
			},
		})
		return &DNSRegistrationReconciler{Client: kubeClient, SecretReader: secretReader}
	}
	runReconcile := func(reconciler *DNSRegistrationReconciler) (reconcile.Result, *ddkubev1alpha1.DNSRegistration) {
		result, err := reconciler.Reconcile(ctx, request)
		Expect(err).NotTo(HaveOccurred())
		updated := &ddkubev1alpha1.DNSRegistration{}
		Expect(reconciler.Get(ctx, request.NamespacedName, updated)).To(Succeed())
		return result, updated
	}
	ready := func(reg *ddkubev1alpha1.DNSRegistration) *metav1.Condition {
		return meta.FindStatusCondition(reg.Status.Conditions, ddkubev1alpha1.DNSRegistrationConditionReady)
	}

	DescribeTable("rejects a custom endpoint before reading its credentials", func(endpoint string) {
		registration.Spec.Provider.Endpoint = new(endpoint)
		reconciler := newReconciler(secret)

		_, updated := runReconcile(reconciler)

		Expect(ready(updated)).To(And(wantConfigFailure, HaveField("Message", ContainSubstring("spec.provider.endpoint"))))
		Expect(secretReads).To(BeEmpty())
	},
		Entry("with a URL", overrideURL),
		Entry("when explicitly empty", ""),
	)

	It("reads only the credentials Secret in the registration's namespace", func() {
		secret.Namespace = "another-namespace"
		reconciler := newReconciler(secret)

		_, updated := runReconcile(reconciler)

		Expect(secretReads).To(Equal([]client.ObjectKey{expectedSecretKey}))
		Expect(ready(updated)).To(And(wantConfigFailure, HaveField("Message", ContainSubstring(expectedSecretKey.String()))))
	})

	It("recovers on the next reconcile after a Secret correction", func() {
		secret.Data = nil
		reconciler := newReconciler(secret)

		_, updated := runReconcile(reconciler)
		Expect(ready(updated)).To(And(wantConfigFailure, HaveField("Message", ContainSubstring("non-empty token key"))))
		Expect(reconciler.Get(ctx, expectedSecretKey, secret)).To(Succeed())
		secret.Data = secretFixture.DeepCopy().Data
		Expect(reconciler.Update(ctx, secret)).To(Succeed())

		_, updated = runReconcile(reconciler)

		Expect(ready(updated)).To(wantReady)
	})

	It("preserves verification state and polling when provider configuration is incomplete", func() {
		registration.Spec.PollInterval = &metav1.Duration{Duration: pollInterval}
		registration.Status = ddkubev1alpha1.DNSRegistrationStatus{
			LastResolvedAddress: lastAddress,
			PendingUpdate:       pending.DeepCopy(),
			UpdateCooldownUntil: deadline.DeepCopy(),
		}
		secret.Data = nil
		reconciler := newReconciler(secret)

		result, updated := runReconcile(reconciler)

		Expect(ready(updated)).To(wantConfigFailure)
		Expect(updated.Status.LastResolvedAddress).To(Equal(lastAddress))
		Expect(updated.Status.PendingUpdate.Address).To(Equal(pendingIP))
		Expect(updated.Status.PendingUpdate.AttemptedAt.Equal(&pending.AttemptedAt)).To(BeTrue())
		Expect(updated.Status.UpdateCooldownUntil.Equal(&deadline)).To(BeTrue())
		Expect(result.RequeueAfter).To(Equal(pollInterval))
	})
})
