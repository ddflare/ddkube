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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	ddkubev1alpha1 "github.com/ddflare/ddkube/api/v1alpha1"
)

var _ = Describe("DNSRegistration Controller", func() {
	Context("When reconciling a resource", func() {
		const (
			resourceName      = "test-resource"
			resourceNamespace = "default"
		)

		ctx := context.Background()

		registrationFixture := &ddkubev1alpha1.DNSRegistration{
			ObjectMeta: metav1.ObjectMeta{
				Name:      resourceName,
				Namespace: resourceNamespace,
			},
			Spec: ddkubev1alpha1.DNSRegistrationSpec{
				FQDN:     "test.example.com",
				Provider: ddkubev1alpha1.DNSProvider{Type: ddkubev1alpha1.DNSProviderConfigMap},
			},
		}
		typeNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: resourceNamespace,
		}
		request := reconcile.Request{NamespacedName: typeNamespacedName}
		expectedReconcileError := BeNil()
		dnsregistration := &ddkubev1alpha1.DNSRegistration{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind DNSRegistration")
			err := k8sClient.Get(ctx, typeNamespacedName, dnsregistration)
			if err != nil && errors.IsNotFound(err) {
				Expect(k8sClient.Create(ctx, registrationFixture.DeepCopy())).To(Succeed())
			}
		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &ddkubev1alpha1.DNSRegistration{}
			err := k8sClient.Get(ctx, typeNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance DNSRegistration")
			Expect(k8sClient.Delete(ctx, resource)).To(Succeed())
		})
		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			controllerReconciler := &DNSRegistrationReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, request)
			Expect(err).To(expectedReconcileError)
			// TODO(user): Add more specific assertions depending on your controller's reconciliation logic.
			// Example: If you expect a certain status condition after reconciliation, verify it here.
		})
	})
})
