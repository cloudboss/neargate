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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ksfw "k8s.io/kube-scheduler/framework"
	k8sfw "k8s.io/kubernetes/pkg/scheduler/framework"

	ngconfig "github.com/cloudboss/neargate/internal/config"
)

func newNodeInfo(node *corev1.Node) ksfw.NodeInfo {
	ni := k8sfw.NewNodeInfo()
	ni.SetNode(node)
	return ni
}

func baseConfig() ngconfig.Config {
	return ngconfig.Config{
		ContainerdVolumeDevice: "/dev/sdf",
		ContainerdVolumeSizeGB: ptr[int32](10),
		ContainerdVolumeType:   "gp3",
		InstanceType:           "m5.large",
	}
}

func TestResolveInstanceConfig(t *testing.T) {
	tests := []struct {
		name        string
		cfg         ngconfig.Config
		annotations map[string]string
		want        ResolvedInstanceConfig
		wantErr     bool
	}{
		{
			name:        "config defaults only, no annotations",
			cfg:         baseConfig(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name:        "empty annotations map",
			cfg:         baseConfig(),
			annotations: map[string]string{},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation overrides instance type",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationInstanceType: "c5.xlarge",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "c5.xlarge",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation overrides volume device",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeDevice: "/dev/xvdf",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/xvdf",
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation overrides volume type",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeType: "io2",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "io2",
			},
		},
		{
			name: "annotation overrides volume size",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeSizeGB: "50",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeSizeGB: ptr[int32](50),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation sets iops",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeIops: "3000",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeIops:   ptr[int32](3000),
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation sets throughput",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeThroughput: "250",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSizeGB:     ptr[int32](10),
				ContainerdVolumeThroughput: ptr[int32](250),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "config sets iops, no annotation override",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeIops = ptr[int32](5000)
				return c
			}(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeIops:   ptr[int32](5000),
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "config sets throughput, no annotation override",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeThroughput = ptr[int32](500)
				return c
			}(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSizeGB:     ptr[int32](10),
				ContainerdVolumeThroughput: ptr[int32](500),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "annotation overrides config iops",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeIops = ptr[int32](5000)
				return c
			}(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeIops: "8000",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeIops:   ptr[int32](8000),
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "annotation overrides config throughput",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeThroughput = ptr[int32](500)
				return c
			}(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeThroughput: "750",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSizeGB:     ptr[int32](10),
				ContainerdVolumeThroughput: ptr[int32](750),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "annotation snapshot nullifies config size",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeSnapshotID: "snap-abc123",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSnapshotID: ptr("snap-abc123"),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "config snapshot nullifies config size",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeSnapshotID = ptr("snap-cfg456")
				c.ContainerdVolumeSizeGB = ptr[int32](100)
				return c
			}(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSnapshotID: ptr("snap-cfg456"),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "annotation snapshot with annotation size, snapshot wins",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeSnapshotID: "snap-abc123",
				ngconfig.AnnotationContainerdVolumeSizeGB:     "100",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSnapshotID: ptr("snap-abc123"),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "annotation snapshot overrides config snapshot",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeSnapshotID = ptr("snap-cfg456")
				return c
			}(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeSnapshotID: "snap-ann789",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeSnapshotID: ptr("snap-ann789"),
				ContainerdVolumeType:       "gp3",
			},
		},
		{
			name: "all annotations override all config values",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeIops = ptr[int32](1000)
				c.ContainerdVolumeThroughput = ptr[int32](125)
				return c
			}(),
			annotations: map[string]string{
				ngconfig.AnnotationInstanceType:               "r5.2xlarge",
				ngconfig.AnnotationContainerdVolumeDevice:     "/dev/xvdg",
				ngconfig.AnnotationContainerdVolumeType:       "io2",
				ngconfig.AnnotationContainerdVolumeIops:       "10000",
				ngconfig.AnnotationContainerdVolumeSizeGB:     "200",
				ngconfig.AnnotationContainerdVolumeThroughput: "1000",
			},
			want: ResolvedInstanceConfig{
				InstanceType:               "r5.2xlarge",
				ContainerdVolumeDevice:     "/dev/xvdg",
				ContainerdVolumeIops:       ptr[int32](10000),
				ContainerdVolumeSizeGB:     ptr[int32](200),
				ContainerdVolumeThroughput: ptr[int32](1000),
				ContainerdVolumeType:       "io2",
			},
		},
		{
			name: "empty annotation values fall through to config",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeIops = ptr[int32](3000)
				return c
			}(),
			annotations: map[string]string{
				ngconfig.AnnotationInstanceType:               "",
				ngconfig.AnnotationContainerdVolumeDevice:     "",
				ngconfig.AnnotationContainerdVolumeType:       "",
				ngconfig.AnnotationContainerdVolumeIops:       "",
				ngconfig.AnnotationContainerdVolumeSizeGB:     "",
				ngconfig.AnnotationContainerdVolumeThroughput: "",
				ngconfig.AnnotationContainerdVolumeSnapshotID: "",
			},
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeIops:   ptr[int32](3000),
				ContainerdVolumeSizeGB: ptr[int32](10),
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "invalid iops annotation returns error",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeIops: "not-a-number",
			},
			wantErr: true,
		},
		{
			name: "invalid size annotation returns error",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeSizeGB: "big",
			},
			wantErr: true,
		},
		{
			name: "invalid throughput annotation returns error",
			cfg:  baseConfig(),
			annotations: map[string]string{
				ngconfig.AnnotationContainerdVolumeThroughput: "fast",
			},
			wantErr: true,
		},
		{
			name: "no config size and no annotation size, no snapshot",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeSizeGB = nil
				return c
			}(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:           "m5.large",
				ContainerdVolumeDevice: "/dev/sdf",
				ContainerdVolumeType:   "gp3",
			},
		},
		{
			name: "config snapshot with config iops and throughput",
			cfg: func() ngconfig.Config {
				c := baseConfig()
				c.ContainerdVolumeSnapshotID = ptr("snap-cfg")
				c.ContainerdVolumeIops = ptr[int32](5000)
				c.ContainerdVolumeThroughput = ptr[int32](500)
				return c
			}(),
			annotations: nil,
			want: ResolvedInstanceConfig{
				InstanceType:               "m5.large",
				ContainerdVolumeDevice:     "/dev/sdf",
				ContainerdVolumeIops:       ptr[int32](5000),
				ContainerdVolumeSnapshotID: ptr("snap-cfg"),
				ContainerdVolumeThroughput: ptr[int32](500),
				ContainerdVolumeType:       "gp3",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveInstanceConfig(
				tt.annotations, tt.cfg,
			)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestFilter(t *testing.T) {
	p := &Plugin{}

	tests := []struct {
		name     string
		pod      *corev1.Pod
		node     *corev1.Node
		wantCode ksfw.Code
	}{
		{
			name: "non-neargate pod passes",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Name: "regular-pod"},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
			},
			wantCode: ksfw.Success,
		},
		{
			name: "neargate pod without instance ID is unschedulable",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ng-pod",
					Annotations: map[string]string{
						ngconfig.AnnotationEnabled: "true",
					},
				},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
			},
			wantCode: ksfw.UnschedulableAndUnresolvable,
		},
		{
			name: "neargate pod matches node with same instance ID",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ng-pod",
					Annotations: map[string]string{
						ngconfig.AnnotationEnabled:    "true",
						ngconfig.AnnotationInstanceID: "i-abc123",
					},
				},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: "node-1",
					Labels: map[string]string{
						ngconfig.LabelInstanceID: "i-abc123",
					},
				},
			},
			wantCode: ksfw.Success,
		},
		{
			name: "neargate pod rejects node with different instance ID",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ng-pod",
					Annotations: map[string]string{
						ngconfig.AnnotationEnabled:    "true",
						ngconfig.AnnotationInstanceID: "i-abc123",
					},
				},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: "node-2",
					Labels: map[string]string{
						ngconfig.LabelInstanceID: "i-def456",
					},
				},
			},
			wantCode: ksfw.UnschedulableAndUnresolvable,
		},
		{
			name: "neargate pod rejects node with no instance ID label",
			pod: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name: "ng-pod",
					Annotations: map[string]string{
						ngconfig.AnnotationEnabled:    "true",
						ngconfig.AnnotationInstanceID: "i-abc123",
					},
				},
			},
			node: &corev1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node-3"},
			},
			wantCode: ksfw.UnschedulableAndUnresolvable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ni := newNodeInfo(tt.node)
			status := p.Filter(context.Background(), nil, tt.pod, ni)
			assert.Equal(t, tt.wantCode, status.Code())
		})
	}
}
