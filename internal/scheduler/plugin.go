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

package scheduler

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/klog/v2"
	ksfw "k8s.io/kube-scheduler/framework"
	k8sfw "k8s.io/kubernetes/pkg/scheduler/framework"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

const (
	Name = "Neargate"

	configPathDefault = "/etc/neargate/config.json"
	keyZone           = "topology.kubernetes.io/zone"
)

// ResolvedInstanceConfig holds the final, resolved configuration for an EC2
// instance launch. Values are determined by overlaying pod annotations on top
// of the global scheduler config defaults.
type ResolvedInstanceConfig struct {
	InstanceType               string
	ContainerdVolumeDevice     string
	ContainerdVolumeIops       *int32
	ContainerdVolumeSizeGB     *int32
	ContainerdVolumeSnapshotID *string
	ContainerdVolumeThroughput *int32
	ContainerdVolumeType       ec2types.VolumeType
	SSHKeyName                 *string
}

type Plugin struct {
	handle    k8sfw.Handle
	ec2Client *ec2.Client
	config    ngconfig.Config

	mu       sync.Mutex
	inflight map[string]struct{}
}

var _ k8sfw.PreFilterPlugin = &Plugin{}
var _ k8sfw.FilterPlugin = &Plugin{}

func New(ctx context.Context, _ runtime.Object, h k8sfw.Handle) (k8sfw.Plugin, error) {
	ngCfg, err := ngconfig.ConfigFromFile(configPath())
	if err != nil {
		return nil, fmt.Errorf("loading neargate config: %w", err)
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(ngCfg.Region))
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}

	return &Plugin{
		handle:    h,
		ec2Client: ec2.NewFromConfig(awsCfg),
		config:    ngCfg,
		inflight:  make(map[string]struct{}),
	}, nil
}

func (p *Plugin) Name() string {
	return Name
}

func (p *Plugin) PreFilter(
	ctx context.Context,
	state ksfw.CycleState,
	pod *corev1.Pod,
	nodes []ksfw.NodeInfo,
) (*k8sfw.PreFilterResult, *ksfw.Status) {
	if pod.Annotations == nil || pod.Annotations[ngconfig.AnnotationEnabled] != "true" {
		return nil, ksfw.NewStatus(ksfw.Success)
	}

	podKey := pod.Namespace + "/" + pod.Name

	instanceID := pod.Annotations[ngconfig.AnnotationInstanceID]
	if len(instanceID) != 0 {
		return p.checkInstance(ctx, podKey, instanceID)
	}

	return p.launchInstance(ctx, pod, podKey)
}

func (p *Plugin) PreFilterExtensions() k8sfw.PreFilterExtensions {
	return nil
}

func (p *Plugin) Filter(
	ctx context.Context,
	state ksfw.CycleState,
	pod *corev1.Pod,
	nodeInfo ksfw.NodeInfo,
) *ksfw.Status {
	if pod.Annotations == nil || pod.Annotations[ngconfig.AnnotationEnabled] != "true" {
		return ksfw.NewStatus(ksfw.Success)
	}

	instanceID := pod.Annotations[ngconfig.AnnotationInstanceID]
	if len(instanceID) == 0 {
		return ksfw.NewStatus(ksfw.UnschedulableAndUnresolvable, "no instance ID yet")
	}

	node := nodeInfo.Node()
	if node.Labels[ngconfig.LabelInstanceID] == instanceID {
		return ksfw.NewStatus(ksfw.Success)
	}

	return ksfw.NewStatus(ksfw.UnschedulableAndUnresolvable,
		fmt.Sprintf("node %s does not match instance %s", node.Name, instanceID))
}

func (p *Plugin) checkInstance(
	ctx context.Context,
	podKey,
	instanceID string,
) (*k8sfw.PreFilterResult, *ksfw.Status) {
	nodeList, err := p.handle.ClientSet().CoreV1().Nodes().List(ctx, metav1.ListOptions{
		LabelSelector: ngconfig.LabelInstanceID + "=" + instanceID,
	})
	if err != nil {
		return nil, ksfw.NewStatus(ksfw.Error, fmt.Sprintf("listing nodes: %v", err))
	}

	if len(nodeList.Items) == 0 {
		return nil, ksfw.NewStatus(ksfw.UnschedulableAndUnresolvable,
			fmt.Sprintf("waiting for node registration for instance %s", instanceID))
	}

	klog.InfoS("node registered for pod", "pod", podKey, "instance", instanceID, "node",
		nodeList.Items[0].Name)
	return nil, ksfw.NewStatus(ksfw.Success)
}

// ResolveInstanceConfig resolves the final instance configuration by overlaying
// pod annotations on top of the global scheduler config defaults. Annotations
// take precedence over config values. If a snapshot ID is set from either
// source, the volume size is forced to nil (the snapshot determines the size).
func ResolveInstanceConfig(
	annotations map[string]string,
	cfg ngconfig.Config,
) (ResolvedInstanceConfig, error) {
	resolved := ResolvedInstanceConfig{
		InstanceType:               cfg.InstanceType,
		ContainerdVolumeDevice:     cfg.ContainerdVolumeDevice,
		ContainerdVolumeIops:       cfg.ContainerdVolumeIops,
		ContainerdVolumeSizeGB:     cfg.ContainerdVolumeSizeGB,
		ContainerdVolumeSnapshotID: cfg.ContainerdVolumeSnapshotID,
		ContainerdVolumeThroughput: cfg.ContainerdVolumeThroughput,
		ContainerdVolumeType:       cfg.ContainerdVolumeType,
		SSHKeyName:                 cfg.SSHKeyName,
	}

	if v := annotations[ngconfig.AnnotationInstanceType]; len(v) > 0 {
		resolved.InstanceType = v
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeDevice]; len(v) > 0 {
		resolved.ContainerdVolumeDevice = v
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeType]; len(v) > 0 {
		resolved.ContainerdVolumeType = ec2types.VolumeType(v)
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeIops]; len(v) > 0 {
		iops, err := strconv.Atoi(v)
		if err != nil {
			e := fmt.Errorf("containerd volume iops must be an integer: %w", err)
			return ResolvedInstanceConfig{}, e
		}
		resolved.ContainerdVolumeIops = ptr(int32(iops))
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeSizeGB]; len(v) > 0 {
		size, err := strconv.Atoi(v)
		if err != nil {
			e := fmt.Errorf("containerd volume size must be an integer: %w", err)
			return ResolvedInstanceConfig{}, e
		}
		resolved.ContainerdVolumeSizeGB = ptr(int32(size))
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeThroughput]; len(v) > 0 {
		throughput, err := strconv.Atoi(v)
		if err != nil {
			e := fmt.Errorf("containerd volume throughput must be an integer: %w", err)
			return ResolvedInstanceConfig{}, e
		}
		resolved.ContainerdVolumeThroughput = ptr(int32(throughput))
	}
	if v := annotations[ngconfig.AnnotationContainerdVolumeSnapshotID]; len(v) > 0 {
		resolved.ContainerdVolumeSnapshotID = ptr(v)
	}
	if v := annotations[ngconfig.AnnotationSSHKeyName]; len(v) > 0 {
		resolved.SSHKeyName = ptr(v)
	}

	// Snapshot determines the volume size if defined.
	if resolved.ContainerdVolumeSnapshotID != nil {
		resolved.ContainerdVolumeSizeGB = nil
	}

	return resolved, nil
}

func (p *Plugin) launchInstance(
	ctx context.Context,
	pod *corev1.Pod,
	podKey string,
) (*k8sfw.PreFilterResult, *ksfw.Status) {
	p.mu.Lock()
	if _, ok := p.inflight[podKey]; ok {
		p.mu.Unlock()
		return nil, ksfw.NewStatus(ksfw.UnschedulableAndUnresolvable,
			fmt.Sprintf("instance launch already in progress for %s", podKey))
	}
	p.inflight[podKey] = struct{}{}
	p.mu.Unlock()

	subnetID, err := p.subnetForPod(pod)
	if err != nil {
		p.clearInflight(podKey)
		return nil, ksfw.NewStatus(ksfw.Error, fmt.Sprintf("selecting subnet: %v", err))
	}

	resolved, err := ResolveInstanceConfig(pod.Annotations, p.config)
	if err != nil {
		p.clearInflight(podKey)
		return nil, ksfw.NewStatus(ksfw.Error, err.Error())
	}

	tagClusterKey := fmt.Sprintf("kubernetes.io/cluster/%s", p.config.ClusterName)
	tagNameValue := fmt.Sprintf("neargate-node-%s:%s/%s", p.config.ClusterName,
		pod.Namespace, pod.Name)

	input := &ec2.RunInstancesInput{
		BlockDeviceMappings: []ec2types.BlockDeviceMapping{
			{
				DeviceName: ptr(resolved.ContainerdVolumeDevice),
				Ebs: &ec2types.EbsBlockDevice{
					DeleteOnTermination: ptr(true),
					Iops:                resolved.ContainerdVolumeIops,
					SnapshotId:          resolved.ContainerdVolumeSnapshotID,
					Throughput:          resolved.ContainerdVolumeThroughput,
					VolumeSize:          resolved.ContainerdVolumeSizeGB,
					VolumeType:          resolved.ContainerdVolumeType,
				},
			},
		},
		ImageId:                           ptr(p.config.AMIID),
		InstanceInitiatedShutdownBehavior: ec2types.ShutdownBehaviorTerminate,
		InstanceType:                      ec2types.InstanceType(resolved.InstanceType),
		KeyName:                           resolved.SSHKeyName,
		MaxCount:                          ptr[int32](1),
		MinCount:                          ptr[int32](1),
		SecurityGroupIds:                  p.config.SecurityGroupIDs,
		SubnetId:                          ptr(subnetID),
		IamInstanceProfile: &ec2types.IamInstanceProfileSpecification{
			Arn: ptr(p.config.IAMInstanceProfileARN),
		},
		TagSpecifications: []ec2types.TagSpecification{
			{
				ResourceType: ec2types.ResourceTypeInstance,
				Tags: []ec2types.Tag{
					{
						Key:   ptr("Name"),
						Value: ptr(tagNameValue),
					},
					{
						Key:   ptr(ngconfig.TagPodName),
						Value: ptr(pod.Name),
					},
					{
						Key:   ptr(ngconfig.TagPodNamespace),
						Value: ptr(pod.Namespace),
					},
					{
						Key:   ptr(ngconfig.TagClusterName),
						Value: ptr(p.config.ClusterName),
					},
					{
						Key:   ptr(tagClusterKey),
						Value: ptr("owned"),
					},
				},
			},
		},
		UserData: func() *string {
			userData, err := p.userDataForPod(pod)
			if err != nil {
				klog.ErrorS(err, "Failed to generate user data", "pod", podKey)
				return nil
			}
			return ptr(userData)
		}(),
	}

	result, err := p.ec2Client.RunInstances(ctx, input)
	if err != nil {
		p.clearInflight(podKey)
		return nil, ksfw.NewStatus(ksfw.Error, fmt.Sprintf("launching instance: %v", err))
	}

	instanceID := aws.ToString(result.Instances[0].InstanceId)
	klog.InfoS("launched instance for pod", "pod", podKey, "instance", instanceID, "subnet",
		subnetID)

	if err := p.annotatePod(ctx, pod, instanceID); err != nil {
		p.clearInflight(podKey)
		return nil, ksfw.NewStatus(ksfw.Error, fmt.Sprintf("annotating pod: %v", err))
	}

	p.clearInflight(podKey)
	return nil, ksfw.NewStatus(ksfw.UnschedulableAndUnresolvable,
		fmt.Sprintf("launched instance %s, waiting for node registration", instanceID))
}

func (p *Plugin) annotatePod(ctx context.Context, pod *corev1.Pod, instanceID string) error {
	podClient := p.handle.ClientSet().CoreV1().Pods(pod.Namespace)
	podCopy := pod.DeepCopy()
	if podCopy.Annotations == nil {
		podCopy.Annotations = make(map[string]string)
	}
	podCopy.Annotations[ngconfig.AnnotationInstanceID] = instanceID
	_, err := podClient.Update(ctx, podCopy, metav1.UpdateOptions{})
	return err
}

func (p *Plugin) subnetForPod(pod *corev1.Pod) (string, error) {
	zones := zonesFromNodeAffinity(pod)
	if len(zones) == 0 {
		return p.config.AnySubnetID()
	}

	for _, zone := range zones {
		if subnetID, ok := p.config.SubnetsByZone[zone]; ok {
			return subnetID, nil
		}
	}

	return "", fmt.Errorf("no subnet configured for zones %v", zones)
}

func zonesFromNodeAffinity(pod *corev1.Pod) []string {
	if pod.Spec.Affinity == nil || pod.Spec.Affinity.NodeAffinity == nil {
		return nil
	}
	required := pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution
	if required == nil {
		return nil
	}

	var zones []string
	for _, term := range required.NodeSelectorTerms {
		for _, expr := range term.MatchExpressions {
			if expr.Key == keyZone && expr.Operator == corev1.NodeSelectorOpIn {
				zones = append(zones, expr.Values...)
			}
		}
	}
	return zones
}

func (p *Plugin) clearInflight(podKey string) {
	p.mu.Lock()
	delete(p.inflight, podKey)
	p.mu.Unlock()
}

func configPath() string {
	if path := os.Getenv("NEARGATE_CONFIG_PATH"); path != "" {
		return path
	}
	return configPathDefault
}

func (p *Plugin) userDataForPod(pod *corev1.Pod) (string, error) {
	return p.config.UserData(pod.Name, pod.Namespace)
}

func ptr[T any](in T) *T {
	return &in
}
