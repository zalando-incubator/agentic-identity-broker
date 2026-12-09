package e2e_test

import (
	"fmt"
	"net/http"
	"os"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/matchers"
)

const gatewayKeyFile = "agentgateway-jwks.json"

var _ = Describe("File key sets for the client-assertion trust anchor", Label(trustAnchorLabel), func() {
	var env *trustAnchorEnv

	BeforeEach(func() {
		env = newTrustAnchorEnv()
	})

	AfterEach(func() {
		env.close()
	})

	fileConfig := func(path string) *ports.Config {
		return env.hybridConfig(ports.ClientAssertionTrustConfig{
			IssuerURI:      env.issuer.URL(),
			JWKSFile:       path,
			JWKSMinRefresh: fastFileMinRefresh,
			JWKSMaxRefresh: fastFileMaxRefresh,
		})
	}

	exchangeStatus := func(key *helpers.LocalKey) int {
		resp := env.exchange(env.upstreamSubjectToken(), env.assertion(key, env.issuer.URL()))
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	outsideMessage := func(path string) string {
		return fmt.Sprintf("%s: jwks_file %q is outside security.trust_material_dir %q", clientAssertionPath, path, env.trust.Path)
	}

	Context("a key-set file inside the trust directory", func() {
		// US2-S1 from specs/052-inline-jwks-trust-anchors/spec.md
		It("starts and verifies client assertions with the file's keys", example("trust-anchors.file.verify"), func() {
			path := env.trust.WriteFile(gatewayKeyFile, helpers.PublicKeySet(env.gateway))
			env.start(fileConfig(path))

			Expect(exchangeStatus(env.gateway)).To(Equal(http.StatusOK))
			Expect(exchangeStatus(helpers.NewLocalES256Key("rogue-2026-10"))).To(Equal(http.StatusUnauthorized))
		})

		// US2-S2 from specs/052-inline-jwks-trust-anchors/spec.md
		It("fails startup for a missing path and for a directory path, naming the setting and the path", example("trust-anchors.file.missing-path"), func() {
			missing := env.trust.File("missing.json")
			Expect(fact("missing_file_error", env.startupFailure(fileConfig(missing)).Error())).To(ContainSubstring(
				fmt.Sprintf("%s: jwks_file %q does not exist", clientAssertionPath, missing)))

			directory := env.trust.File("a-directory")
			Expect(os.Mkdir(directory, 0o755)).To(Succeed())
			Expect(fact("directory_error", env.startupFailure(fileConfig(directory)).Error())).To(ContainSubstring(
				fmt.Sprintf("%s: jwks_file %q is not a regular file", clientAssertionPath, directory)))
		})

		// US2-S8 from specs/052-inline-jwks-trust-anchors/spec.md
		It("starts with the Kubernetes ..data relative-link layout", example("trust-anchors.file.kubernetes-layout"), func() {
			path := env.trust.WriteKubernetesLayout(gatewayKeyFile, helpers.PublicKeySet(env.gateway), "2026_10_16_08_50_00.123")
			env.start(fileConfig(path))

			Expect(exchangeStatus(env.gateway)).To(Equal(http.StatusOK))
		})
	})

	Context("a running broker with a file-based key set", func() {
		var path string

		BeforeEach(func() {
			path = env.trust.WriteKubernetesLayout(gatewayKeyFile, helpers.PublicKeySet(env.gateway), "gen1")
			env.start(fileConfig(path))
		})

		// US2-S3 from specs/052-inline-jwks-trust-anchors/spec.md
		It("applies a replaced file within the refresh bounds and rejects keys the replacement removed", example("trust-anchors.file.rotation"), func() {
			replacement := helpers.NewLocalES256Key("agentgateway-2027-01")
			Expect(exchangeStatus(env.gateway)).To(Equal(http.StatusOK))

			env.trust.SwapKubernetesLayout(gatewayKeyFile, helpers.PublicKeySet(replacement), "gen2")

			Eventually(func() int { return exchangeStatus(replacement) }, 3*time.Second, 100*time.Millisecond).
				Should(Equal(http.StatusOK))
			Eventually(func() int { return exchangeStatus(env.gateway) }, 3*time.Second, 100*time.Millisecond).
				Should(Equal(http.StatusUnauthorized))
			Expect(fact("changed_records", env.logRecords("trust anchor key set changed"))).ToNot(BeEmpty())
		})

		// US2-S4 from specs/052-inline-jwks-trust-anchors/spec.md
		It("keeps verifying after a corrupt re-read, fails closed after the maximum refresh interval, reports degraded health without logging contents, and recovers", example("trust-anchors.file.failed-re-read"), func() {
			const marker = "FILE-CONTENT-MARKER-7f3a9c"
			env.trust.SwapKubernetesLayout(gatewayKeyFile, `{"keys":["`+marker, "gen2")

			Eventually(func() any { return env.healthComponents()["trust_anchor_key_files"] }, 3*time.Second, 50*time.Millisecond).
				Should(Equal("degraded"))
			Expect(exchangeStatus(env.gateway)).To(Equal(http.StatusOK))

			failures := env.logRecords("trust anchor key set re-read failed")
			Expect(fact("re_read_failures", failures)).ToNot(BeEmpty())
			Expect(failures[0]).To(HaveKeyWithValue("trust_anchor", clientAssertionPath))
			Expect(failures[0]).To(HaveKeyWithValue("key_source", "file"))
			Expect(failures[0]).To(HaveKeyWithValue("error_kind", "not_a_jwk_set"))
			Expect(failures[0]).To(HaveKey("last_success_at"))
			Expect(failures[0]).To(HaveKey("fails_closed_at"))
			Expect(env.logs.Raw()).ToNot(ContainSubstring(marker))
			Eventually(func() int { return exchangeStatus(env.gateway) }, 5*time.Second, 100*time.Millisecond).
				Should(Equal(http.StatusInternalServerError))
			stale := env.exchange(env.upstreamSubjectToken(), env.assertion(env.gateway, env.issuer.URL()))
			Expect(stale).To(matchers.HaveStatusCode(http.StatusInternalServerError))
			staleBody := decodeResponseBody(stale)
			Expect(staleBody["error"]).To(Equal("server_error"))
			Expect(staleBody).ToNot(HaveKey("access_token"))
			Expect(fact("health_after_expiry", env.healthComponents()["trust_anchor_key_files"])).To(Equal("degraded"))
			expired := env.logRecords("trust anchor key set expired")
			Expect(fact("expired_records", expired)).To(HaveLen(1))
			Expect(expired[0]).To(HaveKeyWithValue("error_kind", "stale"))

			env.trust.SwapKubernetesLayout(gatewayKeyFile, helpers.PublicKeySet(env.gateway), "gen3")

			Eventually(func() any { return env.healthComponents()["trust_anchor_key_files"] }, 3*time.Second, 50*time.Millisecond).
				Should(Equal("healthy"))
			Expect(fact("recovered_records", env.logRecords("trust anchor key set recovered"))).ToNot(BeEmpty())
			Expect(exchangeStatus(env.gateway)).To(Equal(http.StatusOK))
		})
	})

	Context("key-set paths outside the trust directory", func() {
		// US2-S5 from specs/052-inline-jwks-trust-anchors/spec.md
		It("fails startup without opening a file outside the trust directory", example("trust-anchors.trust-directory.outside-not-opened"), func() {
			fifo := env.trust.File("../outside/config.fifo")
			Expect(syscall.Mkfifo(fifo, 0o600)).To(Succeed())
			DeferCleanup(func() {
				if writer, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = writer.Close()
				}
			})

			built := make(chan error, 1)
			go func() { built <- env.build(fileConfig(fifo)) }()

			var err error
			Eventually(built, 2*time.Second).Should(Receive(&err))
			Expect(err).To(HaveOccurred())
			Expect(fact("startup_error", err.Error())).To(ContainSubstring(outsideMessage(fifo)))
		})

		// US2-S6 from specs/052-inline-jwks-trust-anchors/spec.md
		It("fails startup for a .. escape, a relative-link escape, and an absolute link into the trust directory", example("trust-anchors.trust-directory.escape"), func() {
			env.trust.WriteOutsideFile("secret.json", helpers.PublicKeySet(env.gateway))

			dotDot := env.trust.DotDotPath("secret.json")
			env.expectStartupFailure(fileConfig(dotDot), clientAssertionPath+": jwks_file", "is outside security.trust_material_dir")

			relative := env.trust.LinkRelativeEscape("relative.json", "secret.json")
			Expect(fact("relative_link_error", env.startupFailure(fileConfig(relative)).Error())).To(ContainSubstring(outsideMessage(relative)))

			real := env.trust.WriteFile("real.json", helpers.PublicKeySet(env.gateway))
			absolute := env.trust.LinkAbsolute("absolute.json", real)
			Expect(fact("absolute_link_error", env.startupFailure(fileConfig(absolute)).Error())).To(ContainSubstring(outsideMessage(absolute)))
		})

		// US2-S7 from specs/052-inline-jwks-trust-anchors/spec.md
		It("fails startup for jwks_file when no trust directory is configured", example("trust-anchors.trust-directory.required"), func() {
			path := env.trust.WriteFile(gatewayKeyFile, helpers.PublicKeySet(env.gateway))
			cfg := fileConfig(path)
			cfg.Security.TrustMaterialDir = ""

			Expect(fact("startup_error", env.startupFailure(cfg).Error())).To(ContainSubstring(
				clientAssertionPath + ": jwks_file requires security.trust_material_dir to be set"))
		})
	})
})
