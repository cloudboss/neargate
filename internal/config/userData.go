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

package config

import (
	"encoding/base64"
	"fmt"

	"sigs.k8s.io/yaml"
)

const (
	initScriptDefault = `#!/bin/sh -e
echo ${HOSTNAME} > /etc/hostname

NODE_LABELS=--node-labels=neargate.cloudboss.co/instance-id=${INSTANCE_ID}
NODE_TAINTS=--register-with-taints=neargate.cloudboss.co/managed=true:NoSchedule
echo KUBELET_KEIGHTS_ARGS=\"${NODE_LABELS} ${NODE_TAINTS}\" > /var/lib/kubelet/keights-flags.env

kernel_version=$(uname -r)
mkdir -p /lib/modules/${kernel_version}
mount --bind /.easyto/lib/modules/${kernel_version} /lib/modules/${kernel_version}

mount --bind /.easyto/run /run
mkdir -p /run/runit/supervise
update-service --add /etc/sv/containerd
update-service --add /etc/sv/kubelet-node
`
)

var (
	kernelModulesDefault = []string{
		"br_netfilter",
		"ip6t_REJECT",
		"ipt_REJECT",
		"nf_conntrack_netlink",
		"nf_nat",
		"nf_tables",
		"nft_chain_nat",
		"nft_compat",
		"overlay",
		"veth",
		"xt_MASQUERADE",
		"xt_REDIRECT",
		"xt_addrtype",
		"xt_comment",
		"xt_connmark",
		"xt_conntrack",
		"xt_mark",
		"xt_nat",
		"xt_nfacct",
		"xt_statistic",
	}
	sysctlsDefault = []NameValue{
		{Name: "net.bridge.bridge-nf-call-iptables", Value: "1"},
		{Name: "net.bridge.bridge-nf-call-ip6tables", Value: "1"},
		{Name: "net.ipv4.ip_forward", Value: "1"},
	}
)

type UserDataConfig struct {
	DebugLogging                     bool        `json:"debugLogging"`
	ArtifactBucketName               string      `json:"artifactBucketName"`
	InitScript                       string      `json:"initScript"`
	KernelModules                    []string    `json:"kernelModules"`
	S3PathKubeletBootstrapKubeconfig string      `json:"s3PathKubeletBootstrapKubeconfig"`
	S3PathKubeletConfig              string      `json:"s3PathKubeletConfig"`
	SSMPathCACert                    string      `json:"ssmPathCACert"`
	Sysctls                          []NameValue `json:"sysctls"`
}

type UserData struct {
	Command     []string        `json:"command"`
	Debug       bool            `json:"debug"`
	EnvFrom     []EnvFromSource `json:"env-from"`
	InitScripts []string        `json:"init-scripts"`
	Modules     []string        `json:"modules"`
	Sysctls     []NameValue     `json:"sysctls"`
	Volumes     []Volume        `json:"volumes"`
}

func NewUserData(config UserDataConfig, podName, podNamespace string) UserData {
	if len(config.InitScript) == 0 {
		config.InitScript = initScriptDefault
	}
	kernelModules := append(kernelModulesDefault, config.KernelModules...)
	sysctls := append(sysctlsDefault, config.Sysctls...)

	lifecycleScript := fmt.Sprintf(`#!/bin/sh -e
SVDIR=/etc/sv/neargate-lifecycle-manager
if [ -x ${SVDIR}/run ]; then
    echo POD_NAME=%s > ${SVDIR}/environment
    echo POD_NAMESPACE=%s >> ${SVDIR}/environment
    update-service --add ${SVDIR}
fi
`, podName, podNamespace)

	return UserData{
		Command: []string{"/usr/bin/runsvdir", "/etc/service"},
		Debug:   config.DebugLogging,
		EnvFrom: []EnvFromSource{
			{
				IMDS: &IMDSEnvSource{
					Name: "HOSTNAME",
					Path: "hostname",
				},
			},
			{
				IMDS: &IMDSEnvSource{
					Name: "INSTANCE_ID",
					Path: "instance-id",
				},
			},
		},
		InitScripts: []string{config.InitScript, lifecycleScript},
		Modules:     kernelModules,
		Sysctls:     sysctls,
		Volumes: []Volume{
			{
				EBS: &EBSVolume{
					Device: "/dev/sdf",
					Mount: MountPoint{
						Destination: "/var/lib/containerd",
						FSType:      "ext4",
						Mode:        "0700",
					},
				},
			},
			{
				S3: &S3Volume{
					Bucket:    config.ArtifactBucketName,
					KeyPrefix: config.S3PathKubeletBootstrapKubeconfig,
					Mount: MountPoint{
						Destination: "/etc/kubernetes/bootstrap-kubelet.conf",
					},
				},
			},
			{
				S3: &S3Volume{
					Bucket:    config.ArtifactBucketName,
					KeyPrefix: config.S3PathKubeletConfig,
					Mount: MountPoint{
						Destination: "/var/lib/kubelet/config.yaml",
					},
				},
			},
			{
				SSM: &SSMVolume{
					Path: config.SSMPathCACert,
					Mount: MountPoint{
						Destination: "/etc/kubernetes/pki/ca.crt",
					},
				},
			},
		},
	}
}

func (u UserData) Render() (string, error) {
	yamlBytes, err := yaml.Marshal(u)
	if err != nil {
		return "", fmt.Errorf("unable to render user data to yaml: %w", err)
	}
	return base64.StdEncoding.EncodeToString(yamlBytes), nil
}

type NameValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type EnvFromSource struct {
	IMDS *IMDSEnvSource `json:"imds,omitempty"`
}

type IMDSEnvSource struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type Volume struct {
	EBS *EBSVolume `json:"ebs,omitempty"`
	S3  *S3Volume  `json:"s3,omitempty"`
	SSM *SSMVolume `json:"ssm,omitempty"`
}

type EBSVolume struct {
	Device string     `json:"device"`
	Mount  MountPoint `json:"mount"`
}

type S3Volume struct {
	Bucket    string     `json:"bucket"`
	KeyPrefix string     `json:"key-prefix"`
	Mount     MountPoint `json:"mount"`
}

type SSMVolume struct {
	Path  string     `json:"path"`
	Mount MountPoint `json:"mount"`
}

type MountPoint struct {
	Destination string `json:"destination"`
	FSType      string `json:"fs-type,omitempty"`
	Mode        string `json:"mode,omitempty"`
}
