// Copyright © 2026 Joseph Wright <joseph@cloudboss.co>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package controller

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

func TestMutatePod(t *testing.T) {
	webhookServer := &WebhookServer{
		config: ControllerConfig{
			SchedulerName: "test-scheduler",
		},
	}

	tests := []struct {
		name           string
		pod            *corev1.Pod
		expectPatches  bool
		expectedValues map[string]any
	}{
		{
			name:          "pod without neargate annotation - no mutation",
			pod:           makePod("test-pod", "default", nil),
			expectPatches: false,
		},
		{
			name: "pod with neargate annotation false - no mutation",
			pod: makePod("test-pod", "default", map[string]string{
				ngconfig.AnnotationEnabled: "false",
			}),
			expectPatches: false,
		},
		{
			name: "pod with neargate annotation true - full mutation",
			pod: makePod("test-pod", "default", map[string]string{
				ngconfig.AnnotationEnabled: "true",
			}),
			expectPatches: true,
			expectedValues: map[string]any{
				"schedulerName": "test-scheduler",
				"finalizer":     FinalizerName,
				"nodeSelector": map[string]string{
					ngconfig.LabelManaged: "true",
				},
			},
		},
		{
			name: "pod with existing scheduler name",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Spec.SchedulerName = "existing-scheduler"
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod with existing finalizers",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Finalizers = []string{"existing-finalizer"}
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod with existing tolerations",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Spec.Tolerations = []corev1.Toleration{
					{
						Key:    "some-other-key",
						Effect: corev1.TaintEffectNoExecute,
					},
				}
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod with existing node selector",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Spec.NodeSelector = map[string]string{
					"some-other-label": "value",
				}
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod already has neargate toleration",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Spec.Tolerations = []corev1.Toleration{
					{
						Key:      ngconfig.LabelManaged,
						Effect:   corev1.TaintEffectNoSchedule,
						Operator: corev1.TolerationOpExists,
					},
				}
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod already has neargate node selector",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Spec.NodeSelector = map[string]string{
					ngconfig.LabelManaged: "true",
				}
				return p
			}(),
			expectPatches: true,
		},
		{
			name: "pod already has finalizer",
			pod: func() *corev1.Pod {
				p := makePod("test-pod", "default", map[string]string{
					ngconfig.AnnotationEnabled: "true",
				})
				p.Finalizers = []string{FinalizerName}
				return p
			}(),
			expectPatches: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			podBytes, err := json.Marshal(tt.pod)
			require.NoError(t, err)

			req := &admissionv1.AdmissionRequest{
				UID: "test-uid",
				Object: runtime.RawExtension{
					Raw: podBytes,
				},
			}

			resp := webhookServer.mutatePod(req)

			require.NotNil(t, resp)
			require.Equal(t, types.UID("test-uid"), resp.UID)
			require.True(t, resp.Allowed)

			if !tt.expectPatches {
				assert.Nil(t, resp.Patch)
				assert.Nil(t, resp.PatchType)
				return
			}

			require.NotNil(t, resp.Patch)
			require.NotNil(t, resp.PatchType)
			assert.Equal(t, admissionv1.PatchTypeJSONPatch, *resp.PatchType)

			var patches []JSONPatch
			err = json.Unmarshal(resp.Patch, &patches)
			require.NoError(t, err)

			if tt.expectedValues != nil {
				verifyPatches(t, patches, tt.expectedValues)
			}
		})
	}
}

func TestEscapeJSONPointer(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"simple", "simple"},
		{"with/slash", "with~1slash"},
		{"with~tilde", "with~0tilde"},
		{"with/slash~and~0tilde", "with~1slash~0and~00tilde"},
		{"neargate.cloudboss.co/managed", "neargate.cloudboss.co~1managed"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := escapeJSONPointer(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func makePod(name, ns string, annotations map[string]string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   ns,
			Annotations: annotations,
		},
	}
}

func verifyPatches(t *testing.T, patches []JSONPatch, expected map[string]any) {
	patchMap := make(map[string]any)
	for _, patch := range patches {
		switch patch.Path {
		case "/spec/schedulerName":
			patchMap["schedulerName"] = patch.Value
		case "/metadata/finalizers":
			if finalizers, ok := patch.Value.([]any); ok {
				patchMap["finalizer"] = finalizers[0].(string)
			} else if finalizers, ok := patch.Value.([]string); ok {
				patchMap["finalizer"] = finalizers[0]
			}
		case "/spec/nodeSelector":
			if nodeSelector, ok := patch.Value.(map[string]any); ok {
				strSelector := make(map[string]string)
				for k, v := range nodeSelector {
					strSelector[k] = v.(string)
				}
				patchMap["nodeSelector"] = strSelector
			} else {
				patchMap["nodeSelector"] = patch.Value
			}
		}
	}

	for key, expectedValue := range expected {
		assert.Equal(t, expectedValue, patchMap[key], "mismatch for %s", key)
	}
}
