package opa

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/open-policy-agent/opa/v1/bundle"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/fscontain"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	maxLocalFiles = 1000
	maxLocalBytes = 16 << 20
	localBundle   = "local"
)

// loadLocal reads the bundle directory once through an os.Root over that directory and admits one
// candidate through the same capability check and admission as a managed revision. Nothing is
// polled: a change needs a restart.
func (s *source) loadLocal(dirPath string) error {
	const field = "policy.path"
	close(s.sdkReady)
	dir, err := fscontain.OpenDir(dirPath)
	if err != nil {
		return &configError{field: field, reason: containmentReason(err)}
	}
	defer func() { _ = dir.Close() }()

	files, err := readLocalFiles(dirPath, func() (localFiles, error) { return walkLocalFiles(dir) })
	if err != nil {
		file := ""
		var containErr *fscontain.Error
		if asContain(err, &containErr) {
			file = containErr.Name
		}
		return &configError{field: field, reason: containmentReason(err), file: file}
	}
	modules, others, unsupported := files.modules, files.others, files.unsupported
	if unsupported != "" {
		return &configError{field: field, reason: reasonUnsupportedFile, file: unsupported}
	}
	b, err := readLocalData(others)
	if err != nil {
		return &configError{field: field, reason: reasonInvalidDocument}
	}
	label := localBundle + "=" + b.Manifest.Revision
	s.telemetry.localMode(label, len(modules)+len(others))
	if !s.consider(context.Background(), candidateInput{
		modules:    modules,
		data:       b.Data,
		label:      label,
		configured: []string{localBundle},
		activated:  []string{localBundle},
	}) {
		s.mu.Lock()
		rejected := s.lastRejection
		s.mu.Unlock()
		return fmt.Errorf("%s.policy.path: %w", s.consumer.ConfigField,
			&ports.PolicyNotReadyError{Reason: string(rejected.reason), Name: rejected.rule})
	}
	return nil
}

type localFiles struct {
	modules     map[string]string
	others      map[string][]byte
	unsupported string
}

// maxLocalReads bounds re-reads when a Kubernetes volume switches generations during the read.
const maxLocalReads = 3

// errVolumeGenerationChanged reports a bundle volume that kept switching generations while read.
var errVolumeGenerationChanged = errors.New("bundle volume changed during every read")

// readLocalFiles reads the bundle directory with walk. A Kubernetes ConfigMap or Secret volume
// exposes its files through links into the generation that the top-level ..data link names, and
// the kubelet swaps that link on update. A read during which ..data changed may mix two
// generations, so it is repeated until one generation was read throughout.
func readLocalFiles(dirPath string, walk func() (localFiles, error)) (localFiles, error) {
	for range maxLocalReads {
		before := volumeGeneration(dirPath)
		files, err := walk()
		if err != nil {
			return localFiles{}, err
		}
		if volumeGeneration(dirPath) == before {
			return files, nil
		}
	}
	return localFiles{}, errVolumeGenerationChanged
}

// volumeGeneration returns the target of the top-level ..data link, or "" when there is none. It
// reads only the link name, never content, so it needs no containment.
func volumeGeneration(dirPath string) string {
	target, err := os.Readlink(filepath.Join(dirPath, "..data"))
	if err != nil {
		return ""
	}
	return target
}

func walkLocalFiles(dir *fscontain.Dir) (localFiles, error) {
	files := localFiles{modules: map[string]string{}, others: map[string][]byte{}}
	err := dir.Walk(maxLocalFiles, maxLocalBytes, func(name string) bool {
		if !localFileSupported(name) {
			if files.unsupported == "" {
				files.unsupported = name
			}
			return false
		}
		return true
	}, func(name string, data []byte) error {
		if strings.HasSuffix(name, ".rego") {
			files.modules["/"+name] = string(data)
		} else {
			files.others[name] = data
		}
		return nil
	})
	return files, err
}

// localFileSupported accepts Rego modules, data documents, and the root manifest.
func localFileSupported(name string) bool {
	base := path.Base(name)
	switch {
	case strings.HasSuffix(base, ".rego"):
		return true
	case base == "data.json" || base == "data.yaml" || base == "data.yml":
		return true
	case name == ".manifest":
		return true
	}
	return false
}

// readLocalData reads the data documents and manifest with OPA's bundle reader from the bytes
// already read through the contained directory.
func readLocalData(files map[string][]byte) (bundle.Bundle, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: "/" + name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return bundle.Bundle{}, err
		}
		if _, err := tw.Write(data); err != nil {
			return bundle.Bundle{}, err
		}
	}
	if err := tw.Close(); err != nil {
		return bundle.Bundle{}, err
	}
	if err := gz.Close(); err != nil {
		return bundle.Bundle{}, err
	}
	return bundle.NewCustomReader(bundle.NewTarballLoaderWithBaseURL(&buf, "")).
		WithRegoVersion(ast.RegoV1).
		WithSizeLimitBytes(maxLocalBytes).
		Read()
}

func asContain(err error, target **fscontain.Error) bool {
	return errors.As(err, target)
}
