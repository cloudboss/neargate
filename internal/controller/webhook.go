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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/klog/v2"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

type WebhookServer struct {
	config ControllerConfig
	server *http.Server
}

func NewWebhookServer(cfg ControllerConfig) *WebhookServer {
	mux := http.NewServeMux()
	ws := &WebhookServer{
		config: cfg,
		server: &http.Server{
			Addr:    fmt.Sprintf(":%d", cfg.WebhookPort),
			Handler: mux,
		},
	}

	mux.HandleFunc("/mutate-pods", ws.mutatePods)
	mux.HandleFunc("/health", ws.health)

	return ws
}

func (ws *WebhookServer) Start(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		klog.Info("shutting down webhook server")
		ws.server.Shutdown(context.Background())
	}()

	klog.InfoS("starting webhook server", "port", ws.config.WebhookPort)
	if err := ws.server.ListenAndServeTLS(ws.config.TLSCertFile, ws.config.TLSKeyFile); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("webhook server failed: %w", err)
	}
	return nil
}

func (ws *WebhookServer) health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

func (ws *WebhookServer) mutatePods(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		klog.ErrorS(err, "failed to read request body")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var admissionResponse *admissionv1.AdmissionResponse
	var admissionReview admissionv1.AdmissionReview

	if err := json.Unmarshal(body, &admissionReview); err != nil {
		klog.ErrorS(err, "failed to unmarshal admission review")
		admissionResponse = &admissionv1.AdmissionResponse{
			Result: &metav1.Status{Message: err.Error()},
		}
	} else {
		admissionResponse = ws.mutatePod(admissionReview.Request)
	}

	admissionReview.Response = admissionResponse

	respBytes, err := json.Marshal(admissionReview)
	if err != nil {
		klog.ErrorS(err, "failed to marshal admission response")
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(respBytes)
}

func (ws *WebhookServer) mutatePod(req *admissionv1.AdmissionRequest) *admissionv1.AdmissionResponse {
	var pod corev1.Pod
	if err := json.Unmarshal(req.Object.Raw, &pod); err != nil {
		klog.ErrorS(err, "failed to unmarshal pod")
		return &admissionv1.AdmissionResponse{
			UID: req.UID,
			Result: &metav1.Status{
				Message: err.Error(),
			},
		}
	}

	podLog := klog.KObj(&pod)

	// Check if this pod should be handled by neargate.
	if pod.Annotations == nil || pod.Annotations[ngconfig.AnnotationEnabled] != "true" {
		klog.V(4).InfoS("pod does not have neargate annotation, allowing unchanged", "pod",
			podLog)
		return &admissionv1.AdmissionResponse{
			UID:     req.UID,
			Allowed: true,
		}
	}

	klog.InfoS("mutating neargate pod", "pod", podLog)

	var patches []JSONPatch

	if len(pod.Spec.SchedulerName) == 0 {
		patches = append(patches, JSONPatch{
			Op:    "add",
			Path:  "/spec/schedulerName",
			Value: ws.config.SchedulerName,
		})
	}

	if pod.Finalizers == nil {
		patches = append(patches, JSONPatch{
			Op:    "add",
			Path:  "/metadata/finalizers",
			Value: []string{FinalizerName},
		})
	} else {
		hasFinalizerIndex := -1
		for i, f := range pod.Finalizers {
			if f == FinalizerName {
				hasFinalizerIndex = i
				break
			}
		}
		if hasFinalizerIndex == -1 {
			patches = append(patches, JSONPatch{
				Op:    "add",
				Path:  fmt.Sprintf("/metadata/finalizers/%d", len(pod.Finalizers)),
				Value: FinalizerName,
			})
		}
	}

	// Add toleration for neargate nodes.
	tolerationExists := false
	for _, t := range pod.Spec.Tolerations {
		if t.Key == ngconfig.LabelManaged {
			tolerationExists = true
			break
		}
	}
	if !tolerationExists {
		toleration := corev1.Toleration{
			Key:      ngconfig.LabelManaged,
			Effect:   corev1.TaintEffectNoSchedule,
			Operator: corev1.TolerationOpExists,
		}
		if pod.Spec.Tolerations == nil {
			patches = append(patches, JSONPatch{
				Op:    "add",
				Path:  "/spec/tolerations",
				Value: []corev1.Toleration{toleration},
			})
		} else {
			i := len(pod.Spec.Tolerations)
			patches = append(patches, JSONPatch{
				Op:    "add",
				Path:  fmt.Sprintf("/spec/tolerations/%d", i),
				Value: toleration,
			})
		}
	}

	// Add node selector for neargate nodes.
	if pod.Spec.NodeSelector == nil {
		patches = append(patches, JSONPatch{
			Op:   "add",
			Path: "/spec/nodeSelector",
			Value: map[string]string{
				ngconfig.LabelManaged: "true",
			},
		})
	} else if pod.Spec.NodeSelector[ngconfig.LabelManaged] != "true" {
		labelEscaped := escapeJSONPointer(ngconfig.LabelManaged)
		patches = append(patches, JSONPatch{
			Op:    "add",
			Path:  fmt.Sprintf("/spec/nodeSelector/%s", labelEscaped),
			Value: "true",
		})
	}

	if len(patches) == 0 {
		klog.V(4).InfoS("no mutations needed for pod", "pod", podLog)
		return &admissionv1.AdmissionResponse{
			UID:     req.UID,
			Allowed: true,
		}
	}

	patchBytes, err := json.Marshal(patches)
	if err != nil {
		klog.ErrorS(err, "failed to marshal patches")
		return &admissionv1.AdmissionResponse{
			UID: req.UID,
			Result: &metav1.Status{
				Message: err.Error(),
			},
		}
	}

	klog.V(2).InfoS("applying patches to pod", "pod", podLog, "patches", string(patchBytes))

	patchType := admissionv1.PatchTypeJSONPatch
	return &admissionv1.AdmissionResponse{
		UID:       req.UID,
		Allowed:   true,
		PatchType: &patchType,
		Patch:     patchBytes,
	}
}

type JSONPatch struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

// escapeJSONPointer escapes special characters in JSON pointer paths.
func escapeJSONPointer(s string) string {
	// JSON pointer escaping: ~ becomes ~0, / becomes ~1.
	s = replaceAll(s, "~", "~0")
	s = replaceAll(s, "/", "~1")
	return s
}

func replaceAll(s, old, new string) string {
	var result strings.Builder
	result.Grow(len(s) + strings.Count(s, old)*(len(new)-len(old)))
	for _, r := range s {
		if string(r) == old {
			result.WriteString(new)
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}
