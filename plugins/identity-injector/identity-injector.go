/*
   Copyright The containerd Authors.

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

package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
	"sigs.k8s.io/yaml"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	delegatedidentityv1 "github.com/spiffe/spire-api-sdk/proto/spire/api/agent/delegatedidentity/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/containerd/nri/pkg/api"
	"github.com/containerd/nri/pkg/stub"
)

const (
	// identityKey is the prefix of the key used for identity annotations in the podspec.
	identityKey = "identity.noderesource.dev"

	// Default paths for certificate files in the container
	defaultCertFileName      = "svid.pem"
	defaultKeyFileName       = "key.pem"
	defaultBundleFileName    = "bundle.pem"

	// Path in the container where the identity artifacts will be stored
	defaultMountPath     = "/var/run/spiffe/secrets"
)

var (
	log           *logrus.Logger
	verbose       bool
	spireAdminSocket  string
	hostMountPath string
)

type plugin struct {
	stub         stub.Stub
	delegatedIdentityConn  *grpc.ClientConn
	delegatedIdentityClient delegatedidentityv1.DelegatedIdentityClient
	watchers               map[string]*containerWatcher // key: pod-uid/container-name
	watchersMu             sync.RWMutex
}

// identityConfig represents the configuration for identity injection
type identityConfig struct {
	MountPath  string `json:"mount_path,omitempty"`
	CertFileName  string `json:"cert_file_name,omitempty"`
	KeyFileName    string `json:"key_file_name,omitempty"`
	BundleFileName string `json:"bundle_file_name,omitempty"`
	SpiffeId		string `json:"spiffe_id,omitempty"`
}

// containerWatcher tracks a running certificate watcher for a container
type containerWatcher struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// TODO cover the new Spiffe/Spire Broker Endpoint API

// Synchronize is called when the plugin (re)connects to the runtime. It receives the
// full list of already-running pods and containers so the plugin can rebuild any
// in-memory state that was lost across a restart. Without this, containers that were
// running before a plugin restart would never get their certificate watchers recreated
// and their short-lived SVIDs would eventually expire without renewal.
func (p *plugin) Synchronize(ctx context.Context, pods []*api.PodSandbox, containers []*api.Container) ([]*api.ContainerUpdate, error) {
	log.Infof("Synchronize: rebuilding watchers for %d pods, %d containers", len(pods), len(containers))

	// Build a pod-id → pod map for quick lookup.
	podByID := make(map[string]*api.PodSandbox, len(pods))
	for _, pod := range pods {
		podByID[pod.GetId()] = pod
	}

	for _, ctr := range containers {
		pod, ok := podByID[ctr.GetPodSandboxId()]
		if !ok {
			log.Warnf("Synchronize: no pod found for container %s (pod sandbox id %s), skipping",
				ctr.GetName(), ctr.GetPodSandboxId())
			continue
		}

		// Skip containers that have no identity annotation.
		config, err := parseIdentityConfig(ctr.Name, pod.Annotations)
		if err != nil {
			log.Errorf("Synchronize: %s: failed to parse identity config: %v", containerName(pod, ctr), err)
			continue
		}
		if config == nil {
			continue
		}

		// PID must be non-zero to subscribe to SPIRE; running containers always have one.
		if ctr.GetPid() == 0 {
			log.Warnf("Synchronize: %s: PID not available, skipping watcher rebuild", containerName(pod, ctr))
			continue
		}

		if err := p.injectIdentity(ctx, pod, ctr); err != nil {
			// Log but do not abort: best-effort rebuild for all other containers.
			log.Errorf("Synchronize: %s: failed to rebuild certificate watcher: %v", containerName(pod, ctr), err)
		}
	}

	return nil, nil
}

func (p *plugin) CreateContainer(_ context.Context, pod *api.PodSandbox, container *api.Container) (*api.ContainerAdjustment, []*api.ContainerUpdate, error) {
	if verbose {
		dump("CreateContainer", "pod", pod, "container", container)
	}

	 adjust := &api.ContainerAdjustment{}

	config, err := parseIdentityConfig(container.Name, pod.Annotations)
	if err != nil {
		return nil, nil, err
	}

	if config == nil {
		return nil, nil, nil
	}

	// Create host directory for certificates (will be populated in StartContainer)
	hostDir := getHostDir(hostMountPath, pod.GetUid(), container.Name)
	if err := os.MkdirAll(hostDir, 0755); err != nil {
		return nil, nil, fmt.Errorf("failed to create host directory %s: %w", hostDir, err)
	}

	// Add mount for the certificate directory
	mount := &api.Mount{
		Source:      hostDir,
		Destination: config.MountPath,
		Type:        "bind",
		Options:     []string{"ro", "bind"},
	}
	adjust.AddMount(mount)

	return adjust, nil, nil
}

func (p *plugin) StartContainer(ctx context.Context, pod *api.PodSandbox, container *api.Container) error {
	if verbose {
		dump("StartContainer", "pod", pod, "container", container)
	}

	return p.injectIdentity(ctx, pod, container)
}

// Supporting UpdateContainer() is not required because the container pid does not change when a container is updated.
// Supporting StopContainer() addresses both cases - when the container is intentionally stopped under normal operations (graceful exit?) and when the container is stopped if a container crashes
// Remove the watcher and cleanup the certificates for that container on container stop.
func (p *plugin) StopContainer(ctx context.Context, pod *api.PodSandbox, container *api.Container) ([]*api.ContainerUpdate, error) {
	if verbose {
		dump("RemoveContainer", "pod", pod, "container", container)
	}

	watcherKey := filepath.Join(pod.GetUid(), container.Name)

	// Stop the certificate watcher if it exists
	p.watchersMu.Lock()
	if p.watchers == nil {
		p.watchersMu.Unlock()
		log.Debugf("%s: watchers map is nil", containerName(pod, container))
	} else if watcher, exists := p.watchers[watcherKey]; exists {
		log.Infof("%s: stopping certificate watcher", containerName(pod, container))
		watcher.cancel()
		delete(p.watchers, watcherKey)
		p.watchersMu.Unlock()

		// Wait for watcher to finish (with timeout)
		select {
		case <-watcher.done:
			log.Infof("%s: certificate watcher stopped gracefully", containerName(pod, container))
		case <-ctx.Done():
			log.Warnf("%s: timeout waiting for certificate watcher to stop", containerName(pod, container))
		}
	} else {
		p.watchersMu.Unlock()
	}

	// Clean up certificate files

	hostDir := getHostDir(hostMountPath, pod.GetUid(), container.Name)
	if err := os.RemoveAll(hostDir); err != nil {
		log.Warnf("%s: failed to clean up certificate directory %s: %v", containerName(pod, container), hostDir, err)
	} else {
		log.Infof("%s: cleaned up certificate directory %s", containerName(pod, container), hostDir)
	}

	return nil, nil
}

func (p *plugin) Shutdown(ctx context.Context) {
	log.Infof("Shutdown called, stopping all certificate watchers")

	// Stop all active watchers
	p.watchersMu.Lock()
	if p.watchers == nil {
		p.watchersMu.Unlock()
		log.Warnf("no watchers to stop")
		return
	}

	// Cancel all watchers
	for _, watcher := range p.watchers {
		watcher.cancel()
	}

	// Wait for all watchers to finish (with timeout)
	for _, watcher := range p.watchers {
		select {
		case <-watcher.done:
		case <-ctx.Done():
			log.Warnf("timeout waiting for watcher to stop during shutdown")
		}
	}

	// Held the lock for the whole shutdown process.
	p.watchersMu.Unlock()

	log.Infof("all certificate watchers stopped")
}


func (p *plugin) injectIdentity(ctx context.Context, pod *api.PodSandbox, container *api.Container) error {
	// Check container PID
	if container.Pid == 0 {
		return fmt.Errorf("%s container PID not available", containerName(pod, container))
	}

	config, err := parseIdentityConfig(container.Name, pod.Annotations)
	if err != nil {
		return err
	}

	if config == nil {
		return nil
	}

	if verbose {
		dump(containerName(pod, container), "identity config", config)
	}

	// Get host directory for certificates
	hostDir := getHostDir(hostMountPath, pod.GetUid(), container.Name)

	// Start watching for certificate updates using streaming API
	// This will automatically receive new certificates when they're rotated
	if err := p.startCertificateWatcher(ctx, pod, container, int32(container.Pid), hostDir, config); err != nil {
		return fmt.Errorf("failed to start certificate watcher: %w", err)
	}

	return nil
}

// startCertificateWatcher starts a goroutine that watches for certificate updates
// using the SPIRE Delegated Identity API streaming interface (SubscribeToX509SVIDs).
// This automatically receives new certificates when they're rotated by SPIRE.
func (p *plugin) startCertificateWatcher(ctx context.Context, pod *api.PodSandbox, ctr *api.Container, pid int32, hostDir string, config *identityConfig) error {
	watcherKey := filepath.Join(pod.GetUid(), ctr.Name)

	// TODO: race condition - this check and the registration near the end of the function are separate lock
	// sections (see the TODO at the registration site). Check-and-register an in-flight placeholder atomically
	// under one write lock here instead of only checking under RLock.
	// Check if watcher already exists
	p.watchersMu.RLock()
	if p.watchers == nil {
		p.watchersMu.RUnlock()
		return fmt.Errorf("%s: watchers map is nil", containerName(pod, ctr))
	}

	if _, exists := p.watchers[watcherKey]; exists {
		p.watchersMu.RUnlock()
		log.Debugf("%s: certificate watcher already running", containerName(pod, ctr))
		return nil
	}
	p.watchersMu.RUnlock()

	// Create cancellable context for this watcher
	// ctx is request-scoped: pkg/adaptation/plugin.go:807-808 cancels it as soon as the StartContainer RPC returns.
	// Deriving the long-lived watcher from that context therefore cancels both SPIRE streams immediately,
	// preventing certificate rotation and potentially the initial write.
	// Detach the watcher lifetime and continue stopping it explicitly from StopContainer/Shutdown.
	watcherCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	// Buffered so a goroutine that signals and then exits immediately never blocks.
	svidReady   := make(chan error, 1)
	bundleReady := make(chan error, 1)

	// Use WaitGroup to coordinate both goroutines
	var wg sync.WaitGroup
	wg.Add(2) // We have 2 goroutines: SVID watcher and bundle watcher

	// Goroutine to wait for both watchers to finish and then close done channel.
	// The watcher map entry is registered only after setup succeeds (below), so this
	// cleanup goroutine may race a delete that already happened in the error path —
	// that is safe because delete on a missing key is a no-op.
	go func() {
		wg.Wait()
		close(done)
		p.watchersMu.Lock()
		delete(p.watchers, watcherKey)
		p.watchersMu.Unlock()
		log.Infof("%s: watcher stopped", containerName(pod, ctr))
	}()

	// Start the SVID watcher goroutine
	go func() {
		defer wg.Done()
		// TODO once Recv errors are retried, do not cancel the shared watcherCtx on a normal/retryable exit,
		// otherwise a retrying SVID watcher still kills the bundle watcher (and vice versa). Keep explicit
		// cancel via containerWatcher.cancel (StopContainer/Shutdown) and the setupErr path.
		defer cancel() // Cancel context on exit to stop the other goroutine
		defer log.Infof("%s: SVID watcher stopped", containerName(pod, ctr))

		req := &delegatedidentityv1.SubscribeToX509SVIDsRequest{
			Pid: pid,
		}

		// Use SPIRE Delegated Identity API to subscribe to certificate updates
		// This automatically handles certificate rotation - when SPIRE rotates certs,
		// new certificates are pushed to the stream
		stream, err := p.delegatedIdentityClient.SubscribeToX509SVIDs(watcherCtx, req)

		if err != nil {
			// Error here means that there is no way to fetch certificates for the requested pid.
			// Signal the setup failure so the caller can propagate it instead of starting
			// the container with an empty mount directory.
			svidReady <- fmt.Errorf("%s: failed to subscribe to X509 SVIDs: %w", containerName(pod, ctr), err)
			return
		}

		// Track whether the caller has already been unblocked for the initial write.
		svidPrimed := false

		// Process streaming updates
		// This loop also takes care of retrying to fetch certificates
		for {
			if err := watcherCtx.Err(); err != nil {
				// Context cancelled is an expected shutdown path (StopContainer/Shutdown),
				// not an application error — log at Info, not Error.
				log.Infof("%s: SVID watcher context cancelled: %v", containerName(pod, ctr), err)
				if !svidPrimed {
					svidReady <- fmt.Errorf("%s: SVID watcher cancelled before initial write: %w", containerName(pod, ctr), err)
				}
				return
			}

			// TODO classify gRPC errors from Recv() and re-subscribe with bounded backoff instead of returning.
			// Context: review comment says a transient Recv failure (agent restart, socket interruption)
			// permanently ends this watcher; the deferred cancel() also kills the bundle watcher, the map
			// entry is then deleted and nothing restarts it, so the workload keeps expiring credentials.
			// A stream cannot be resumed, so call SubscribeToX509SVIDs again (SPIRE sends the full current
			// state first; confirm processSvidUpdate is idempotent). Use status.Code(err) from
			// google.golang.org/grpc/status, and errors.Is(err, io.EOF) for io.EOF:
			//   - exit quietly: watcherCtx.Err() != nil, codes.Canceled (StopContainer/Shutdown/setup failure)
			//   - retry with backoff: io.EOF, Unavailable, DeadlineExceeded, Internal, Unknown,
			//     ResourceExhausted (longer backoff); Aborted/Unauthenticated are uncertain, treat as retryable
			//   - probably terminal or low-cap retry, log loudly: InvalidArgument, NotFound (may be a transient
			//     registration race right after container start), PermissionDenied, FailedPrecondition,
			//     Unimplemented
			// The code-to-category mapping is inferred from standard gRPC semantics; verify against the SPIRE
			// delegatedidentity service source/docs. Safest fallback: retry everything except Canceled.
			// Backoff: exponential ~1s..30s with jitter, reset after a successful Recv (not after a successful
			// subscribe), sleep via select on timer and watcherCtx.Done(), make durations overridable for tests.
			// Keep the fail-fast svidReady error before svidPrimed; only retry after priming.
			// Suggested shape: an isRetryable(err) helper with unit tests, then a retry loop in both watchers.
			resp, err := stream.Recv()
			if err != nil {
				log.Errorf("%s: SVID stream error: %v", containerName(pod, ctr), err)
				if !svidPrimed {
					svidReady <- fmt.Errorf("%s: SVID stream closed before initial write: %w", containerName(pod, ctr), err)
				}
				return
			}

			// processSvidUpdate returns nil (not an error) when the SVID list is empty,
			// treating it as a transient "not yet minted" state — keep looping.
			if err := p.processSvidUpdate(containerName(pod, ctr), pid, hostDir, config, resp.X509Svids); err != nil {
				log.Errorf("%s: failed to process certificate update: %v", containerName(pod, ctr), err)
				if !svidPrimed {
					svidReady <- fmt.Errorf("%s: initial SVID write failed: %w", containerName(pod, ctr), err)
				}
				// TODO distinguish disk/filesystem I/O errors from content errors here (see TODO above writeCerts).
				// this error is a fatal error which should stop further execution/processing
				return
			}

			// Signal readiness only after a non-empty SVID has been written to disk.
			if !svidPrimed && len(resp.X509Svids) > 0 {
				svidPrimed = true
				svidReady <- nil
			}
		}
	}()

	// Start the bundle watcher goroutine
	go func() {
		defer wg.Done()
		// TODO same as the SVID watcher: do not cancel the shared watcherCtx on a retryable exit.
		defer cancel() // Cancel context on exit to stop the other goroutine
		defer log.Infof("%s: bundle watcher stopped", containerName(pod, ctr))

		log.Infof("%s: starting bundle stream", containerName(pod, ctr))

		req := &delegatedidentityv1.SubscribeToX509BundlesRequest{}

		log.Infof("%s: requesting bundle stream using delegated identity API", containerName(pod, ctr))

		// Use SPIRE Delegated Identity API to subscribe to bundle updates
		// This automatically handles bundle rotation - when SPIRE rotates bundles,
		// new bundles are pushed to the stream
		stream, err := p.delegatedIdentityClient.SubscribeToX509Bundles(watcherCtx, req)

		if err != nil {
			// Signal the setup failure so the caller can propagate it.
			bundleReady <- fmt.Errorf("%s: failed to subscribe to X509 Bundles: %w", containerName(pod, ctr), err)
			return
		}

		// Track whether the caller has already been unblocked for the initial write.
		bundlePrimed := false

		// Process streaming updates
		for {
			if err := watcherCtx.Err(); err != nil {
				// Context cancelled is an expected shutdown path (StopContainer/Shutdown),
				// not an application error — log at Info, not Error.
				log.Infof("%s: bundle watcher context cancelled: %v", containerName(pod, ctr), err)
				if !bundlePrimed {
					bundleReady <- fmt.Errorf("%s: bundle watcher cancelled before initial write: %w", containerName(pod, ctr), err)
				}
				return
			}

			// TODO classify gRPC errors and re-subscribe with bounded backoff, same as the SVID watcher
			// (see the TODO above stream.Recv() there for the full context and error code classification).
			resp, err := stream.Recv()
			if err != nil {
				log.Errorf("%s: bundle stream error: %v", containerName(pod, ctr), err)
				if !bundlePrimed {
					bundleReady <- fmt.Errorf("%s: bundle stream closed before initial write: %w", containerName(pod, ctr), err)
				}
				return
			}

			// processBundleUpdate returns nil (not an error) when caCertificates is empty,
			// treating it as a transient state — keep looping.
			if err := p.processBundleUpdate(containerName(pod, ctr), hostDir, config, resp.CaCertificates); err != nil {
				log.Errorf("%s: failed to process bundle update: %v", containerName(pod, ctr), err)
				if !bundlePrimed {
					bundleReady <- fmt.Errorf("%s: initial bundle write failed: %w", containerName(pod, ctr), err)
				}
				// TODO distinguish disk/filesystem I/O errors from parse errors here (see TODO above writeCerts).
				return
			}

			// Signal readiness only after a non-empty bundle has been written to disk.
			if !bundlePrimed && len(resp.CaCertificates) > 0 {
				bundlePrimed = true
				bundleReady <- nil
			}

			log.Infof("%s: bundle updated", containerName(pod, ctr))
		}
	}()

	// Block until both the SVID and bundle have been written to the host directory
	// for the first time, or until the request context (bounded by the NRI plugin
	// request timeout) is done.
	// The goroutines continue running after this point for certificate rotation;
	// they use watcherCtx, which is detached from the request context.
	setupCtx := ctx

	// Collect exactly one signal from each goroutine (svidReady and bundleReady).
	// Each channel is buffered(1) and each goroutine sends at most once, so neither
	// goroutine can block on a send regardless of whether we read the channel.
	// On the first error or timeout we break early; the second goroutine may send
	// later into its buffered channel and the value is simply never read — no leak,
	// no deadlock.
	var setupErr error
	for range 2 {
		select {
		case err := <-svidReady:
			if err != nil {
				setupErr = err
			}
		case err := <-bundleReady:
			if err != nil {
				setupErr = err
			}
		case <-setupCtx.Done():
			setupErr = fmt.Errorf("%s: timed out waiting for initial SVID and bundle writes", containerName(pod, ctr))
		}
		if setupErr != nil {
			break
		}
	}

	if setupErr != nil {
		// cancel is idempotent: a goroutine's defer cancel() may have already fired
		// if it exited due to a stream error; calling it again here is safe and
		// ensures the peer goroutine is also stopped when we return early.
		//
		// This also covers the case of initial write timeout case.
		// Cancelling watcherCtx here makes the blocked stream.Recv()/Subscribe calls
		// return with a Canceled error, so both goroutines exit, call wg.Done(), and the
		// cleanup goroutine closes done.
		cancel()
		// The watcher map entry has not been registered yet (registration is below),
		// so there is nothing to delete here.
		return setupErr
	}

	// TODO: race condition - duplicate watchers for the same container. The "already exists" check at the top of
	// this function and this registration are separate lock sections with a long wait in between, so a background
	// rebuild (Synchronize) and a concurrent StartContainer for the same watcherKey can both pass the check. The
	// second registration here would overwrite the first, and the first watcher could then never be cancelled.
	// Fix: under a single lock, check and register an in-flight placeholder entry up front (before setup), then
	// fill in/replace it here and remove it on setup failure.
	//
	// TODO: race condition - a rebuild in progress is invisible to StopContainer. The watcher is only put in
	// p.watchers after setup succeeds (below), so if a container is stopped while its background rebuild
	// (Synchronize) is still waiting for the first write, StopContainer finds nothing to cancel and removes the
	// host directory. The rebuild then finishes, registers a watcher, and rewrites certificates for a dead
	// container: a leaked watcher and a stale directory.
	//
	// Possible Fix: register an entry (with its cancel func) up front, before setup, so every rebuild is "tracked" and
	// StopContainer and Shutdown can cancel it. This is the same in-flight placeholder entry as proposed in the
	// duplicate-watcher TODO above; on setup failure or cancellation remove it, and after setup re-check that
	// the entry was not cancelled/removed before writing certificates.
	//
	// Both artifacts are on disk. Register the watcher entry now so that
	// StopContainer/Shutdown can find and cancel it.  Doing this after setup
	// avoids a window where StopContainer could see a half-initialised entry.
	p.watchersMu.Lock()
	p.watchers[watcherKey] = &containerWatcher{
		cancel: cancel,
		done:   done,
	}
	p.watchersMu.Unlock()

	return nil
}

// processSvidUpdate processes certificate updates from the delegated identity API
func (p *plugin) processSvidUpdate(containerName string, pid int32, hostDir string, config *identityConfig, x509Svids []*delegatedidentityv1.X509SVIDWithKey) error {

	if len(x509Svids) == 0 {
		log.Warnf("%s: received empty SVID update for PID %d", containerName, pid)

		// It could take Spire some milliseconds to mint certificates.
		// By not returning error ensures that the for loop in startCertificateWatcher() will also act as retry logic
		return nil
	}

	// TODO implement using hint to select relevant svid in case response has multiple svids
	// Get the default SVID
	svidWithKey := x509Svids[0]

	trustDomain, err := spiffeid.TrustDomainFromString(svidWithKey.X509Svid.Id.TrustDomain)
	if err != nil {
		log.Errorf("%s: failed to parse trust domain: %v", containerName, err)
		return err
	}

	// Compute SpiffeID and compare to the configured SpiffeID from the podspec
	spiffeId, err := spiffeid.FromPath(trustDomain, svidWithKey.X509Svid.Id.Path)
	if err != nil {
		log.Errorf("%s: failed to parse spiffe id from path: %v", containerName, err)
		return err
	}
	log.Infof("%s: parsed spiffe id %s for PID %d", containerName, spiffeId, pid)

	if config.SpiffeId != "" && config.SpiffeId != spiffeId.String() {
		return fmt.Errorf("SpiffeId received from Spire Agent does not match the SpiffeId configured in the Podspec")
	}


	// Parse DER encoded certs
	// We loop through each certificate because CertChain gives us certificates
	// one at a time (like separate files). We can't use x509.ParseCertificates()
	// because that function expects all certificates glued together into one big blob.
	certs := make([]*x509.Certificate, 0, len(svidWithKey.X509Svid.CertChain))

	for _, certDER := range svidWithKey.X509Svid.CertChain {
		cert, err := x509.ParseCertificate(certDER)
		if err != nil {
			log.Errorf("%s: failed to parse certificate: %v", containerName, err)
			return err
		}
		certs = append(certs, cert)
	}


	// Parse the DER-encoded private key
	privateKey, err := x509.ParsePKCS8PrivateKey(svidWithKey.X509SvidKey)
	if err != nil {
		log.Errorf("%s: failed to parse private key for %s: %v", containerName, spiffeId, err)
		return err
	}

	// Re-marshal to PKCS#8 DER format
	// (Even though we already have 'der', re-marshaling is good practice
	// if you've modified the key or need to ensure standard formatting)
	encodedPrivateKey, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return fmt.Errorf("failed to marshal private key: %v", err)
	}

	// Write updated certificates to host filesystem
	if err := writeX509Content(hostDir, config, certs, encodedPrivateKey); err != nil {
		return fmt.Errorf("failed to write certificates: %w", err)
	}

	log.Infof("%s: certificates updated for PID %d (SPIFFE ID: %s, expires: %d)",
		containerName, pid, svidWithKey.X509Svid.Id.String(), svidWithKey.X509Svid.ExpiresAt)

	return nil
}

// processBundleUpdate processes bundle updates from the delegated identity API
func (p *plugin) processBundleUpdate(containerName string, hostDir string, config *identityConfig, caCertificates map[string][]byte) error {
	if len(caCertificates) == 0 {
		log.Warnf("%s: received empty bundle update", containerName)

		// By not returning error ensures that the for loop in startCertificateWatcher() will also act as retry logic
		return nil
	}

	log.Infof("%s: received bundle update with %d trust domains", containerName, len(caCertificates))

	var bundleSet []*x509.Certificate

	// Among all the containers interacting with a Spire Agent through the NRI Identity Plugin,
	// if a trust domain is not used by any container/pod interacting with this agent,
	// it means that the agent is misconfigured and that trust domain should be removed from the agent.
	// Parse all CA certificates from all trust domains
	for trustDomain, certDERs := range caCertificates {
		if verbose {
			log.Infof("%s: processing bundle for trust domain %s", containerName, trustDomain)
		}

		bundle, err := x509.ParseCertificates(certDERs)
		if err != nil {
			log.Errorf("%s: failed to parse CA certificate for trust domain %s: %v", containerName, trustDomain, err)
			return err
		}

		for _, cert := range bundle {
			bundleSet = append(bundleSet, cert)
		}
	}

	// Write bundle to filesystem
	bundleFile := path.Join(hostDir, config.BundleFileName)
	if err := writeCerts(bundleFile, bundleSet); err != nil {
		return fmt.Errorf("failed to write bundle: %w", err)
	}

	log.Infof("%s: bundle written with %d CA certificates", containerName, len(bundleSet))
	return nil
}

// writeCertificates writes certificates to the host filesystem
// Standalone utility function only performing file I/O operations and doesn't need access to plugin state.
// TODO implement SpiffeFS https://github.com/spiffe/spiffefs
func writeX509Content(hostDir string, config *identityConfig, certs []*x509.Certificate, privateKey []byte) error {
	svidFile := path.Join(hostDir, config.CertFileName)
	svidKeyFile := path.Join(hostDir, config.KeyFileName)

	if err := writeCerts(svidFile, certs); err != nil {
		return err
	}

	if err := writePrivateKey(svidKeyFile, privateKey); err != nil {
		return err
	}

	return nil
}

// TODO handle disk/filesystem I/O errors from writeCerts() and writePrivateKey() separately from content errors.
// Context: os.WriteFile can fail with e.g. ENOSPC, a read-only/remounted filesystem, a missing hostDir or
// changed permissions. The callers in startCertificateWatcher (SVID and bundle watchers) currently treat any
// error from processSvidUpdate/processBundleUpdate as fatal, so the watcher exits and the workload is left
// with expiring credentials. I/O errors can be transient and should be retried (e.g. wrap them in a
// dedicated error type, then have the watcher break out of the Recv loop and re-subscribe with bounded
// backoff so SPIRE resends the current state), while content/config errors (bad trust domain, SPIFFE ID
// mismatch, unparsable cert/key) can stay fatal or be retried only slowly.
// A failed write can also leave a truncated file or a cert/key mismatch until the next successful write.
//
// TODO implement following Github Copilot Suggestion for writeCerts() method:
// Certificate/bundle files are written non-atomically (os.WriteFile directly to the target path).
// Workloads can observe partial/truncated PEM content during rotation if they read while a write is in progress.
// Write to a temp file in the same directory and rename it into place (atomic on POSIX),
// optionally fsync as needed, to ensure readers always see a complete file.
func writeCerts(file string, certs []*x509.Certificate) error {
	var pemData []byte
	for _, cert := range certs {

		// TODO implement not writing expired certs
		b := &pem.Block{
			Type:  "CERTIFICATE",
			Bytes: cert.Raw,
		}
		pemData = append(pemData, pem.EncodeToMemory(b)...)
	}
	return os.WriteFile(file, pemData, 0644)
}

// TODO handle disk/filesystem I/O errors from os.WriteFile here too (see TODO above writeCerts()).
// Same non-atomic write concern applies: a failure can leave a truncated key file or a cert/key mismatch.
func writePrivateKey(file string, privateKey []byte) error {
	b := &pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: privateKey,
	}

	return os.WriteFile(file, pem.EncodeToMemory(b), 0600)
}

func parseIdentityConfig(ctr string, annotations map[string]string) (*identityConfig, error) {
	var config identityConfig

	annotation := getAnnotation(annotations, identityKey, ctr)
	if annotation == nil {
		return nil, nil
	}

	if err := yaml.Unmarshal(annotation, &config); err != nil {
		return nil, fmt.Errorf("invalid identity annotation %q: %w", string(annotation), err)
	}

	// Set default paths if not specified
	if config.MountPath == "" {
		config.MountPath = defaultMountPath
	}
	if config.CertFileName == "" {
		config.CertFileName = defaultCertFileName
	}
	if config.KeyFileName == "" {
		config.KeyFileName = defaultKeyFileName
	}
	if config.BundleFileName == "" {
		config.BundleFileName = defaultBundleFileName
	}

	if config.CertFileName == config.KeyFileName ||
		config.CertFileName == config.BundleFileName ||
		config.KeyFileName == config.BundleFileName {
		return nil, fmt.Errorf("identity artifact filenames must be distinct")
	}

	for _, filename := range []string{config.CertFileName, config.KeyFileName, config.BundleFileName} {
		if path.IsAbs(filename) || filename == "." || filename == ".." || path.Base(filename) != filename {
			return nil, fmt.Errorf("identity artifact filename %q must be a base name", filename)
		}
	}

	return &config, nil
}

func getAnnotation(annotations map[string]string, mainKey, ctr string) []byte {
	for _, key := range []string {
		mainKey + "/container." + ctr,
		mainKey + "/pod",
		mainKey,
	} {
		if key == "" || key[0] == '/' {
			continue
		}
		if value, ok := annotations[key]; ok {
			return []byte(value)
		}
	}

	return nil
}

// Construct a container name for log messages.
func containerName(pod *api.PodSandbox, container *api.Container) string {
	if pod != nil {
		return pod.Name + "/" + container.Name
	}
	return container.Name
}

func ensureUnixPrefix(path string) string {
	if strings.HasPrefix(path, "unix://") {
		return path
	}
	return "unix://" + path
}

func getHostDir(hostMountPath, podUuid, containerName string ) string {
	return filepath.Join(hostMountPath, podUuid, containerName)
}

// Dump one or more objects, with an optional global prefix and per-object tags.
func dump(args ...interface{}) {
	var (
		prefix string
		idx    int
	)

	if len(args)&0x1 == 1 {
		prefix = args[0].(string)
		idx++
	}

	for ; idx < len(args)-1; idx += 2 {
		tag, obj := args[idx], args[idx+1]
		msg, err := yaml.Marshal(obj)
		if err != nil {
			log.Infof("%s: %s: failed to dump object: %v", prefix, tag, err)
			continue
		}

		if prefix != "" {
			log.Infof("%s: %s:", prefix, tag)
			for _, line := range strings.Split(strings.TrimSpace(string(msg)), "\n") {
				log.Infof("%s:    %s", prefix, line)
			}
		} else {
			log.Infof("%s:", tag)
			for _, line := range strings.Split(strings.TrimSpace(string(msg)), "\n") {
				log.Infof("  %s", line)
			}
		}
	}
}

func main() {
	var (
		pluginIdx string
		opts      []stub.Option
		err       error
	)

	log = logrus.StandardLogger()
	log.SetFormatter(&logrus.TextFormatter{
		PadLevelText: true,
	})

	flag.StringVar(&pluginIdx, "idx", "", "plugin index to register to NRI")
	flag.BoolVar(&verbose, "verbose", false, "enable (more) verbose logging")
	flag.StringVar(&spireAdminSocket, "spire-admin-socket", "/run/spire/admin-socket/admin.sock", "SPIRE Delegated Identity API socket path")
	flag.StringVar(&hostMountPath, "host-mount-path", "/var/run/spiffe/secrets/", "Host Volume that will be used for writing identity artifacts of workloads")
	flag.Parse()

	if pluginIdx != "" {
		opts = append(opts, stub.WithPluginIdx(pluginIdx))
	}

	// Fail closed: if a request times out (for example minting SVIDs takes longer than request timeout),
	// loses its connection or causes a protocol error while handling a request,
	// the runtime fails the request (e.g. container creation) instead of proceeding without identity injection.
	opts = append(opts, stub.WithFailurePolicy(&api.FailurePolicy{FailRequest: true}))

	p := &plugin{
		watchers: make(map[string]*containerWatcher),
	}

	p.delegatedIdentityConn, err = grpc.NewClient(
		ensureUnixPrefix(spireAdminSocket),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)

	if err != nil {
		log.Fatalf("failed to create SPIRE Delegated Identity API client: %v", err)
	}

	defer p.delegatedIdentityConn.Close()

	p.delegatedIdentityClient = delegatedidentityv1.NewDelegatedIdentityClient(p.delegatedIdentityConn)

	if p.stub, err = stub.New(p, opts...); err != nil {
		log.Fatalf("failed to create plugin stub: %v", err)
	}

	err = p.stub.Run(context.Background())
	if err != nil {
		log.Errorf("plugin exited with error %v", err)
		os.Exit(1)
	}
}
