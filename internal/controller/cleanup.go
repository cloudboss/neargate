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
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

const (
	resyncPeriod = 10 * time.Minute
)

type CleanupController struct {
	clientset    kubernetes.Interface
	ec2Client    *ec2.Client
	podInformer  cache.SharedIndexInformer
	nodeInformer cache.SharedIndexInformer
	queue        workqueue.TypedRateLimitingInterface[string]
	stopCh       chan struct{}
}

type CleanupItem struct {
	PodKey     string
	InstanceID string
}

func NewCleanupController(clientset kubernetes.Interface, ec2Client *ec2.Client) *CleanupController {
	factory := informers.NewSharedInformerFactory(clientset, resyncPeriod)

	podInformer := factory.Core().V1().Pods().Informer()
	nodeInformer := factory.Core().V1().Nodes().Informer()

	queue := workqueue.NewTypedRateLimitingQueue(workqueue.DefaultTypedControllerRateLimiter[string]())

	controller := &CleanupController{
		clientset:    clientset,
		ec2Client:    ec2Client,
		podInformer:  podInformer,
		nodeInformer: nodeInformer,
		queue:        queue,
		stopCh:       make(chan struct{}),
	}

	// Watch for pod updates
	_, err := podInformer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		UpdateFunc: controller.handlePodUpdate,
	})
	if err != nil {
		runtime.HandleError(fmt.Errorf("failed to add pod event handler: %w", err))
	}

	return controller
}

func (c *CleanupController) Start(ctx context.Context) error {
	defer runtime.HandleCrash()
	defer c.queue.ShutDown()

	klog.Info("starting cleanup controller")

	go c.podInformer.Run(c.stopCh)
	go c.nodeInformer.Run(c.stopCh)

	if !cache.WaitForCacheSync(c.stopCh, c.podInformer.HasSynced, c.nodeInformer.HasSynced) {
		return fmt.Errorf("timed out waiting for caches to sync")
	}

	klog.Info("cleanup controller caches synced, starting workers")

	go c.runWorker(ctx)

	<-ctx.Done()
	klog.Info("stopping cleanup controller")
	close(c.stopCh)
	return nil
}

func (c *CleanupController) runWorker(ctx context.Context) {
	for c.processNextWorkItem(ctx) {
	}
}

func (c *CleanupController) processNextWorkItem(ctx context.Context) bool {
	key, shutdown := c.queue.Get()
	if shutdown {
		return false
	}

	defer c.queue.Done(key)

	if err := c.processItem(ctx, key); err != nil {
		runtime.HandleError(fmt.Errorf("failed to process %q: %w", key, err))
		c.queue.AddRateLimited(key)
		return true
	}

	c.queue.Forget(key)
	return true
}

func (c *CleanupController) handlePodUpdate(oldObj, newObj any) {
	oldPod, ok := oldObj.(*corev1.Pod)
	if !ok {
		runtime.HandleError(fmt.Errorf("expected Pod, got %T", oldObj))
		return
	}

	newPod, ok := newObj.(*corev1.Pod)
	if !ok {
		runtime.HandleError(fmt.Errorf("expected Pod, got %T", newObj))
		return
	}

	// Only care about neargate pods.
	if newPod.Annotations == nil || newPod.Annotations[ngconfig.AnnotationEnabled] != "true" {
		return
	}

	// Check if pod has our finalizer.
	if !slices.Contains(newPod.Finalizers, FinalizerName) {
		return
	}

	// Check if pod is marked for deletion or reached terminal phase.
	shouldCleanup := false

	podLog := klog.KObj(newPod)

	if newPod.DeletionTimestamp != nil {
		klog.InfoS("pod marked for deletion, scheduling cleanup", "pod", podLog)
		shouldCleanup = true
	} else if newPod.Status.Phase == corev1.PodSucceeded ||
		newPod.Status.Phase == corev1.PodFailed {
		if oldPod.Status.Phase != newPod.Status.Phase {
			klog.InfoS("pod reached terminal phase, scheduling cleanup", "pod", podLog,
				"phase", newPod.Status.Phase)
			shouldCleanup = true
		}
	}

	if shouldCleanup {
		key := fmt.Sprintf("%s/%s", newPod.Namespace, newPod.Name)
		c.queue.Add(key)
	}
}

func (c *CleanupController) processItem(ctx context.Context, key string) error {
	namespace, name, err := cache.SplitMetaNamespaceKey(key)
	if err != nil {
		return fmt.Errorf("invalid key %q: %w", key, err)
	}

	pod, err := c.clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get pod %s: %w", key, err)
	}

	if pod.Annotations == nil || pod.Annotations[ngconfig.AnnotationEnabled] != "true" {
		return nil
	}

	if !slices.Contains(pod.Finalizers, FinalizerName) {
		return nil
	}

	podLog := klog.KObj(pod)

	instanceID := pod.Annotations[ngconfig.AnnotationInstanceID]
	if len(instanceID) == 0 {
		klog.InfoS("pod has no instance id annotation, removing finalizer", "pod", podLog)
		return c.removeFinalizer(ctx, pod)
	}

	klog.InfoS("cleaning up resources for pod", "pod", podLog, "instance-id", instanceID)

	if err := c.terminateInstance(ctx, instanceID); err != nil {
		return fmt.Errorf("failed to terminate instance %s: %w", instanceID, err)
	}

	if err := c.deleteNode(ctx, instanceID); err != nil {
		klog.ErrorS(err, "failed to delete node, continuing", "instance-id", instanceID)
		// Don't fail the whole process if node deletion fails.
	}

	// Remove finalizer to allow pod deletion.
	return c.removeFinalizer(ctx, pod)
}

func (c *CleanupController) terminateInstance(ctx context.Context, instanceID string) error {
	klog.InfoS("terminating ec2 instance", "instance-id", instanceID)

	_, err := c.ec2Client.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
		InstanceIds: []string{instanceID},
	})
	if err != nil {
		return fmt.Errorf("terminating instance: %w", err)
	}

	klog.InfoS("successfully terminated ec2 instance", "instance-id", instanceID)
	return nil
}

func (c *CleanupController) deleteNode(ctx context.Context, instanceID string) error {
	// Find node by instance ID label
	nodes, err := c.clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("%s=%s", ngconfig.LabelInstanceID, instanceID),
	})
	if err != nil {
		return fmt.Errorf("listing nodes: %w", err)
	}

	for _, node := range nodes.Items {
		klog.InfoS("deleting node", "node", node.Name, "instance-id", instanceID)
		err := c.clientset.CoreV1().Nodes().Delete(ctx, node.Name, metav1.DeleteOptions{})
		if err != nil {
			return fmt.Errorf("deleting node %s: %w", node.Name, err)
		}
		klog.InfoS("successfully deleted node", "node", node.Name, "instance-id",
			instanceID)
	}

	if len(nodes.Items) == 0 {
		klog.InfoS("no nodes found for instance id", "instance-id", instanceID)
	}

	return nil
}

func (c *CleanupController) removeFinalizer(ctx context.Context, pod *corev1.Pod) error {
	podCopy := pod.DeepCopy()

	var newFinalizers []string
	for _, f := range podCopy.Finalizers {
		if f != FinalizerName {
			newFinalizers = append(newFinalizers, f)
		}
	}
	podCopy.Finalizers = newFinalizers

	options := metav1.UpdateOptions{}
	_, err := c.clientset.CoreV1().Pods(pod.Namespace).Update(ctx, podCopy, options)

	if err != nil {
		return fmt.Errorf("unable to remove finalizer from pod %s: %w", klog.KObj(pod), err)
	}

	klog.InfoS("removed finalizer from pod", "pod", klog.KObj(pod))
	return nil
}
