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
	"sync"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
)

// Run starts the neargate controller, which handles:
//   - Mutating admission webhook: injects schedulerName, nodeSelector,
//     and tolerations on pods annotated with neargate.cloudboss.co/enabled=true.
//   - Cleanup: terminates EC2 instances and removes node objects when
//     pods are deleted or complete.
func Run(ctx context.Context) error {
	cfg, err := ConfigFromFile(configPath())
	if err != nil {
		return err
	}

	klog.InfoS("starting neargate controller", "config", cfg)

	restConfig, err := rest.InClusterConfig()
	if err != nil {
		return err
	}

	clientset, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return err
	}

	awsConfig, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}

	ec2Client := ec2.NewFromConfig(awsConfig)

	var wg sync.WaitGroup
	errorCh := make(chan error, 2)

	// Start webhook server.
	wg.Add(1)
	go func() {
		defer wg.Done()
		webhookServer := NewWebhookServer(cfg)
		if err := webhookServer.Start(ctx); err != nil {
			errorCh <- err
		}
	}()

	// Start cleanup controller.
	wg.Add(1)
	go func() {
		defer wg.Done()
		cleanupController := NewCleanupController(clientset, ec2Client)
		if err := cleanupController.Start(ctx); err != nil {
			errorCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		klog.Info("context cancelled, shutting down controller")
	case err := <-errorCh:
		klog.ErrorS(err, "controller component failed")
		return err
	}

	wg.Wait()
	return nil
}
