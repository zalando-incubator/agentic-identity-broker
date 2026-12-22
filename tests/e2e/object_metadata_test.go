package e2e_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// metadataBroker is one broker under test: Admin and End-User servers over
// one store, with every telemetry signal captured.
type metadataBroker struct {
	store     *storageadapter.Adapter
	admin     *bootstrap.TestServer
	enduser   *bootstrap.TestServer
	upstream  *helpers.MockUpstreamOAuth2Server
	telemetry helpers.TelemetryCapture
	serviceID id.ServiceID
	setID     id.PermissionSetID
	agent     *storagedomain.Agent
	// endUserBodies records every End-User response body the runtime journey read.
	endUserBodies []string
}

type adminReply struct {
	status int
	body   map[string]any
	raw    string
	header http.Header
}

// newMetadataBroker must run in a setup node: it registers each resource's
// cleanup as it acquires it, so a failed setup still tears down.
func newMetadataBroker(store *storageadapter.Adapter) *metadataBroker {
	ctx := context.Background()
	logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelDebug)
	tracerProvider, spans := bootstrap.NewInMemoryTracerProvider()
	DeferCleanup(func() { Expect(tracerProvider.Shutdown(ctx)).To(Succeed()) })
	metrics := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(metrics))
	DeferCleanup(func() { Expect(meterProvider.Shutdown(ctx)).To(Succeed()) })
	previousMeterProvider := otel.GetMeterProvider()
	otel.SetMeterProvider(meterProvider)
	DeferCleanup(func() { otel.SetMeterProvider(previousMeterProvider) })
	upstream := helpers.NewMockUpstreamOAuth2Server()
	DeferCleanup(upstream.Close)
	service := fixtures.GitHubService()
	service.Endpoints.TokenEndpoint = upstream.URL() + "/oauth/token"
	service.Endpoints.AuthorizeEndpoint = upstream.URL() + "/oauth/authorize"
	Expect(store.Services().Create(ctx, service)).To(Succeed())
	Expect(fixtures.SeedPlaceholderGrantData(ctx, store, service.ID)).To(Succeed())
	agent := fixtures.ValidAgent()
	Expect(store.Agents().Create(ctx, agent)).To(Succeed())
	application, err := bootstrap.NewServerFactory(approvalTestConfig(upstream.URL()), logger).BuildAppWithTracerProvider(store, tracerProvider)
	Expect(err).NotTo(HaveOccurred())
	enduser, err := bootstrap.NewEndUserTestServer(application, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(enduser.Close)
	admin, err := bootstrap.NewAdminTestServer(application, logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(admin.CloseListener)
	return &metadataBroker{
		store: store, admin: admin, enduser: enduser, upstream: upstream,
		telemetry: helpers.TelemetryCapture{Logs: logs, Spans: spans, Metrics: metrics},
		serviceID: service.ID, setID: fixtures.PlaceholderPermissionSetID, agent: agent,
	}
}

func newClonedMetadataBroker() *metadataBroker {
	factory := bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelWarn))
	store, err := factory.NewTestStorage()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(factory.CloseStorage(store)).To(Succeed()) })
	return newMetadataBroker(store)
}

func newPostgresMetadataBroker() *metadataBroker {
	ctx := context.Background()
	fixture, err := bootstrap.NewPostgresFixture(ctx)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(fixture.Close(ctx)).To(Succeed()) })
	store := externalIDPostgresStorage(fixture)
	DeferCleanup(func() { Expect(store.Close(ctx)).To(Succeed()) })
	return newMetadataBroker(store)
}

func (b *metadataBroker) adminRequest(method, path, body string) adminReply {
	return b.adminRequestWithHeaders(method, path, body, nil)
}

func (b *metadataBroker) adminRequestWithHeaders(method, path, body string, headers map[string]string) adminReply {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	requestHeaders := map[string]string{"Content-Type": "application/json"}
	for name, value := range headers {
		requestHeaders[name] = value
	}
	response, err := b.admin.DirectRequest(method, path, fixtures.AdminPrincipal().String(), requestHeaders, reader)
	ExpectWithOffset(2, err).NotTo(HaveOccurred())
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	ExpectWithOffset(2, err).NotTo(HaveOccurred())
	reply := adminReply{status: response.StatusCode, raw: string(raw), header: response.Header}
	_ = json.Unmarshal(raw, &reply.body)
	return reply
}

func (b *metadataBroker) expectAdmin(method, path, body string, status int) adminReply {
	reply := b.adminRequest(method, path, body)
	ExpectWithOffset(1, reply.status).To(Equal(status), reply.raw)
	return reply
}

func (b *metadataBroker) expectNoSentinelLeaks() {
	ExpectWithOffset(1, b.telemetry.SentinelLeaks(fixtures.MetadataSentinels())).To(BeEmpty())
}

func (b *metadataBroker) auditRecords(event string) int {
	records, err := b.telemetry.Logs.Records()
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	count := 0
	for _, record := range records {
		if record["event"] == event {
			count++
		}
	}
	return count
}

func (b *metadataBroker) storedAgent(agentID string) *storagedomain.Agent {
	agent, err := b.store.Agents().Get(context.Background(), id.MustParseAgentID(agentID))
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return agent
}

func metadataAgentBody(setID id.PermissionSetID, metadata string) string {
	body := `{"display_name":"Review Bot","description":"Reviews pull requests","permission_sets":[{"permission_set_id":"` +
		setID.String() + `","requirement_type":"optional"}]}`
	if metadata == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"metadata":` + metadata + `}`
}

func metadataServiceBody(displayName, metadata string) string {
	body := `{"display_name":"` + displayName + `","client_id":"atlas-client","client_secret":"atlas-secret",` +
		`"issuer_uri":"https://atlas.example.test","discovery":{"enable_discovery":false},` +
		`"endpoints":{"token_endpoint":"https://atlas.example.test/token","authorize_endpoint":"https://atlas.example.test/authorize"},` +
		`"scopes":[{"scope_value":"read","description":"Read"}]}`
	if metadata == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"metadata":` + metadata + `}`
}

// metadataPermissionSetBody composes a set of the placeholder set's capability on serviceID.
func metadataPermissionSetBody(name string, serviceID id.ServiceID, metadata string) string {
	body := `{"name":"` + name + `","description":"Read access","capabilities":[{"capability_id":"` +
		fixtures.CapabilityIDFor(fixtures.PlaceholderPermissionSetID, serviceID).String() + `","requirement_type":"optional"}]}`
	if metadata == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"metadata":` + metadata + `}`
}

// metadataResources returns a write path for each resource, each creating a
// new resource with the given metadata.
func (b *metadataBroker) metadataCreators() map[string]func(metadata string) adminReply {
	return map[string]func(string) adminReply{
		"agent": func(metadata string) adminReply {
			return b.adminRequest(http.MethodPost, "/api/agents", metadataAgentBody(b.setID, metadata))
		},
		"service": func(metadata string) adminReply {
			return b.adminRequest(http.MethodPost, "/api/services", metadataServiceBody("Atlas "+id.NewServiceID().String(), metadata))
		},
		"permission set": func(metadata string) adminReply {
			return b.adminRequest(http.MethodPost, "/api/permission-sets", metadataPermissionSetBody("Set "+id.NewPermissionSetID().String(), b.serviceID, metadata))
		},
		"capability group": func(metadata string) adminReply {
			return b.adminRequest(http.MethodPost, "/api/capability-groups", metadataCapabilityGroupBody(id.NewCapabilityGroupID().String(), b.serviceID, metadata))
		},
	}
}

// metadataCapabilityGroupBody is a one-capability group whose canonical IDs derive from suffix;
// metadata, when set, is the group's.
func metadataCapabilityGroupBody(suffix string, serviceID id.ServiceID, metadata string) string {
	body := `{"canonical_id":"group-` + suffix + `","name":"Repositories","description":"Repository access","capabilities":[` +
		`{"canonical_id":"repo-read-` + suffix + `","name":"Read repositories","description":"Read repositories","read_only":true,` +
		`"service_scopes":[{"service_id":"` + serviceID.String() + `","scopes":["repo"]}]}]}`
	if metadata == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"metadata":` + metadata + `}`
}

func (b *metadataBroker) resourceCounts() [4]int {
	ctx := context.Background()
	agents, err := b.store.Agents().List(ctx)
	Expect(err).NotTo(HaveOccurred())
	services, err := b.store.Services().List(ctx)
	Expect(err).NotTo(HaveOccurred())
	sets, err := b.store.PermissionSets().List(ctx, id.ServiceID{})
	Expect(err).NotTo(HaveOccurred())
	groups, err := b.store.CapabilityGroups().List(ctx)
	Expect(err).NotTo(HaveOccurred())
	return [4]int{len(agents), len(services), len(sets), len(groups)}
}

func metadataServiceAccountBody(canonicalID, jwt, metadata string) string {
	body := `{"canonical_id":"` + canonicalID + `","kind":"jwt_bearer","scopes":["read"],` +
		`"credential":{"format":"signed_jwt","jwt":"` + jwt + `"}}`
	if metadata == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"metadata":` + metadata + `}`
}

func (b *metadataBroker) serviceAccountsPath(rest string) string {
	return "/api/services/" + b.serviceID.String() + "/service-accounts" + rest
}

func (b *metadataBroker) storedServiceAccounts() []*model.ServiceAccount {
	accounts, err := b.store.ServiceAccounts().ListByService(context.Background(), b.serviceID)
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return accounts
}

func (b *metadataBroker) storedCiphertext(account *model.ServiceAccount) []byte {
	ciphertext, err := account.Credential.GetCiphertext()
	ExpectWithOffset(1, err).NotTo(HaveOccurred())
	return ciphertext
}

var _ = Describe("Labels and annotations on Agents, Services, Permission Sets, and Service Accounts", func() {
	var broker *metadataBroker

	Context("when GitOps reconciles an Agent on PostgreSQL", func() {
		BeforeEach(func() {
			broker = newPostgresMetadataBroker()
		})

		// Scenario US1.2 from specs/20261127-093439-object-labels-annotations/spec.md
		It("should treat a reconcile with reordered metadata keys as a no-op without write or audit", example("agent-registration.metadata.reconcile-reordered"), func() {
			selector := "/api/agents?external_id=" + url.QueryEscape("urn:example:ai-registry:agent:review-bot")
			created := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, fixtures.SentinelMetadataJSON()), http.StatusCreated)
			stored := broker.storedAgent(created.body["id"].(string))
			random := rand.New(rand.NewPCG(20261127, 93439))
			for range 100 {
				body := metadataAgentBody(broker.setID, helpers.ShuffledMetadataJSON(fixtures.SentinelLabels(), fixtures.SentinelAnnotations(), random))
				replay := broker.expectAdmin(http.MethodPut, selector, body, http.StatusOK)
				Expect(replay.body["updated_at"]).To(Equal(created.body["updated_at"]))
				Expect(replay.body["metadata"]).To(Equal(created.body["metadata"]))
			}
			Expect(broker.storedAgent(created.body["id"].(string)).UpdatedAt).To(Equal(stored.UpdatedAt))
			Expect(broker.auditRecords("agents.agent.updated")).To(BeZero())
			broker.expectNoSentinelLeaks()
		})
	})

	Context("with PostgreSQL storage", func() {
		BeforeEach(func() {
			broker = newClonedMetadataBroker()
		})

		Context("when an operator manages Agent metadata", func() {
			// Scenario US1.1 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should return submitted labels and annotations on create, read, and list", example("agent-registration.metadata.create"), func() {
				random := rand.New(rand.NewPCG(1, 1))
				created := broker.expectAdmin(http.MethodPost, "/api/agents", metadataAgentBody(broker.setID, helpers.ShuffledMetadataJSON(fixtures.SentinelLabels(), fixtures.SentinelAnnotations(), random)), http.StatusCreated)
				want := map[string]any{"labels": stringMap(fixtures.SentinelLabels()), "annotations": stringMap(fixtures.SentinelAnnotations())}
				Expect(created.body["metadata"]).To(Equal(want))
				Expect(created.raw).To(ContainSubstring(`"labels":{"deployment":"local","sentinel.example.com/zz-label-7f3a9c":"zz-label-value-7f3a9c","team.example.com/owner":"platform"}`))
				read := broker.expectAdmin(http.MethodGet, "/api/agents/"+created.body["id"].(string), "", http.StatusOK)
				Expect(read.body["metadata"]).To(Equal(want))
				list := broker.expectAdmin(http.MethodGet, "/api/agents", "", http.StatusOK)
				Expect(list.raw).To(ContainSubstring(`"metadata":{"labels":{"deployment":"local",`))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US1.3 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should update and audit a label-only change without metadata in the audit record", example("agent-registration.metadata.reconcile-label-change"), func() {
				selector := "/api/agents?external_id=review-bot"
				created := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				before := broker.storedAgent(created.body["id"].(string)).UpdatedAt
				labels := fixtures.SentinelLabels()
				labels["deployment"] = "production"
				broker.telemetry.Logs.Reset()
				updated := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, fixtures.MetadataJSON(labels, fixtures.SentinelAnnotations())), http.StatusOK)
				Expect(updated.body["metadata"].(map[string]any)["labels"]).To(HaveKeyWithValue("deployment", "production"))
				Expect(broker.storedAgent(created.body["id"].(string)).UpdatedAt).To(BeTemporally(">", before))
				Expect(fact("updated_audit_records", broker.auditRecords("agents.agent.updated"))).To(Equal(1))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US1.4 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should store omitted or empty metadata maps as empty on every Agent write path", example("agent-registration.metadata.full-replacement"), func() {
				full := fixtures.SentinelMetadataJSON()
				created := broker.expectAdmin(http.MethodPost, "/api/agents", metadataAgentBody(broker.setID, ""), http.StatusCreated)
				Expect(created.body).NotTo(HaveKey("metadata"))
				agentPath := "/api/agents/" + created.body["id"].(string)
				broker.expectAdmin(http.MethodPut, agentPath, metadataAgentBody(broker.setID, full), http.StatusOK)
				cleared := broker.expectAdmin(http.MethodPut, agentPath, metadataAgentBody(broker.setID, `{}`), http.StatusOK)
				Expect(cleared.body).NotTo(HaveKey("metadata"))
				Expect(broker.storedAgent(created.body["id"].(string)).ObjectMetadata.IsEmpty()).To(BeTrue())
				selector := "/api/agents?external_id=review-bot"
				broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, full), http.StatusCreated)
				labelsOnly := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, `{"labels":{"tier":"gold"}}`), http.StatusOK)
				Expect(labelsOnly.body["metadata"]).To(Equal(map[string]any{"labels": map[string]any{"tier": "gold"}}))
				omitted := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, ""), http.StatusOK)
				Expect(omitted.body).NotTo(HaveKey("metadata"))
				Expect(broker.storedAgent(omitted.body["id"].(string)).ObjectMetadata.IsEmpty()).To(BeTrue())
			})

			// Scenario US1.5 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should reject null metadata and treat null labels or annotations as empty on every Agent write path", example("agent-registration.metadata.null"), func() {
				selector := "/api/agents?external_id=review-bot"
				created := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				before := broker.storedAgent(created.body["id"].(string))
				idPath := "/api/agents/" + created.body["id"].(string)
				for _, write := range [][2]string{{http.MethodPost, "/api/agents"}, {http.MethodPut, idPath}, {http.MethodPut, selector}} {
					rejected := broker.expectAdmin(write[0], write[1], metadataAgentBody(broker.setID, `null`), http.StatusBadRequest)
					Expect(rejected.body).To(Equal(map[string]any{"error": "validation failed", "message": "metadata must not be null"}), write[1])
				}
				after := broker.storedAgent(created.body["id"].(string))
				Expect(after.UpdatedAt).To(Equal(before.UpdatedAt))
				Expect(after.ObjectMetadata.Equal(before.ObjectMetadata)).To(BeTrue())
				Expect(broker.resourceCounts()[0]).To(Equal(2), "no Agent was created")

				goClient := `{"labels":null,"annotations":{"note":"x"}}`
				for _, write := range [][2]string{{http.MethodPut, selector}, {http.MethodPut, idPath}} {
					updated := broker.expectAdmin(write[0], write[1], metadataAgentBody(broker.setID, goClient), http.StatusOK)
					Expect(updated.body["metadata"]).To(Equal(map[string]any{"annotations": map[string]any{"note": "x"}}), write[1])
				}
				posted := broker.expectAdmin(http.MethodPost, "/api/agents", metadataAgentBody(broker.setID, `{"labels":{"tier":"gold"},"annotations":null}`), http.StatusCreated)
				Expect(posted.body["metadata"]).To(Equal(map[string]any{"labels": map[string]any{"tier": "gold"}}))
			})
		})

		Context("when an operator submits invalid metadata", func() {
			// Scenario US2.1 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should reject invalid label keys and values on every resource and store nothing", example("agent-registration.metadata.invalid-label"), example("permission-sets.capability-groups.metadata-shared-rules"), func() {
				before := broker.resourceCounts()
				invalid := map[string]string{
					`{"labels":{" deployment":"local"}}`:                          "metadata.labels contains an invalid key",
					`{"labels":{"Team.example.com/owner":"platform"}}`:            "metadata.labels contains an invalid key",
					`{"labels":{"a/b/c":"x"}}`:                                    "metadata.labels contains an invalid key",
					`{"labels":{"deployment":"local "}}`:                          "metadata.labels contains an invalid value",
					`{"labels":{"deployment":"` + strings.Repeat("v", 64) + `"}}`: "metadata.labels contains an invalid value",
					`{"labels":{"deployment":"a","deployment":"b"}}`:              "metadata.labels contains a duplicate key",
				}
				for resource, create := range broker.metadataCreators() {
					for metadata, message := range invalid {
						reply := create(metadata)
						Expect(reply.status).To(Equal(http.StatusBadRequest), resource+" "+metadata)
						Expect(reply.body).To(Equal(map[string]any{"error": "validation failed", "message": message}), resource+" "+metadata)
					}
				}
				Expect(broker.resourceCounts()).To(Equal(before))
			})

			// Scenario US2.2 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should reject reserved-prefix keys and accept look-alike prefixes on every resource", example("agent-registration.metadata.reserved-key"), func() {
				for resource, create := range broker.metadataCreators() {
					for _, metadata := range []string{
						`{"labels":{"agenticidentitybroker.dev/tier":"gold"}}`,
						`{"annotations":{"policy.agenticidentitybroker.dev/note":"x"}}`,
					} {
						reply := create(metadata)
						Expect(reply.status).To(Equal(http.StatusBadRequest), resource)
						Expect(reply.body["message"]).To(HaveSuffix("contains a reserved key"), resource)
					}
					accepted := create(`{"labels":{"example.agenticidentitybroker.dev.evil.com/tier":"gold"}}`)
					Expect(accepted.status).To(Equal(http.StatusCreated), resource+" "+accepted.raw)
					Expect(accepted.body["metadata"]).To(Equal(map[string]any{"labels": map[string]any{"example.agenticidentitybroker.dev.evil.com/tier": "gold"}}), resource)
				}
			})

			// Scenario US2.3 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should accept 64 labels and 65536 annotation bytes and reject one more", example("agent-registration.metadata.limits"), func() {
				selector := "/api/agents?external_id=boundaries"
				created := broker.expectAdmin(http.MethodPut, selector, metadataAgentBody(broker.setID, ""), http.StatusCreated)
				paths := []string{selector, "/api/agents/" + created.body["id"].(string)}
				Expect(fixtures.DecodedMetadataSize(fixtures.AnnotationsOfDecodedSize(65536))).To(Equal(65536))
				Expect(fixtures.DecodedMetadataSize(fixtures.EscapedAnnotationsOfDecodedSize(65536))).To(Equal(65536))
				for _, path := range paths {
					for _, accepted := range []string{
						fixtures.MetadataJSON(fixtures.LabelsOfCount(64), nil),
						fixtures.MetadataJSON(nil, fixtures.AnnotationsOfDecodedSize(65536)),
						fixtures.MetadataJSON(fixtures.LabelsOfCount(64), fixtures.EscapedAnnotationsOfDecodedSize(65536)),
					} {
						broker.expectAdmin(http.MethodPut, path, metadataAgentBody(broker.setID, accepted), http.StatusOK)
					}
					for rejected, message := range map[string]string{
						fixtures.MetadataJSON(fixtures.LabelsOfCount(65), nil):                      "metadata.labels contains more than 64 entries",
						fixtures.MetadataJSON(nil, fixtures.AnnotationsOfDecodedSize(65537)):        "metadata.annotations exceeds 65536 bytes",
						fixtures.MetadataJSON(nil, fixtures.EscapedAnnotationsOfDecodedSize(65537)): "metadata.annotations exceeds 65536 bytes",
					} {
						Expect(broker.expectAdmin(http.MethodPut, path, metadataAgentBody(broker.setID, rejected), http.StatusBadRequest).body["message"]).To(Equal(message))
					}
				}
				stored := broker.storedAgent(created.body["id"].(string)).ObjectMetadata
				Expect(stored.Labels()).To(HaveLen(64))
				Expect(fixtures.DecodedMetadataSize(stored.Annotations())).To(Equal(65536))
			})

			// Scenario US2.4 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should name the map and rule without echoing the submitted key or value", func() {
				for resource, create := range broker.metadataCreators() {
					for metadata, message := range map[string]string{
						`{"labels":{"` + fixtures.MetadataSentinelLabelKey + `":"` + fixtures.MetadataSentinelLabelValue + ` "}}`: "metadata.labels contains an invalid value",
						`{"annotations":{"agenticidentitybroker.dev/` + fixtures.MetadataSentinelLabelValue + `":"x"}}`:           "metadata.annotations contains a reserved key",
					} {
						reply := create(metadata)
						Expect(reply.body).To(Equal(map[string]any{"error": "validation failed", "message": message}), resource)
						for _, sentinel := range fixtures.MetadataSentinels() {
							Expect(reply.raw).NotTo(ContainSubstring(sentinel), resource)
						}
					}
				}
				broker.expectNoSentinelLeaks()
			})

			// Scenario US2.5 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should keep keys that differ only in case distinct and exactly as sent", example("agent-registration.metadata.literal"), example("permission-sets.capability-groups.metadata-literal"), func() {
				for resource, create := range broker.metadataCreators() {
					reply := create(`{"labels":{"exposure":"internal","Exposure":"public"},"annotations":{"Example.com/Owner":"x","example.com/owner":"y"}}`)
					Expect(reply.status).To(Equal(http.StatusCreated), resource+" "+reply.raw)
					Expect(reply.raw).To(ContainSubstring(`"labels":{"Exposure":"public","exposure":"internal"}`), resource)
					Expect(reply.raw).To(ContainSubstring(`"annotations":{"Example.com/Owner":"x","example.com/owner":"y"}`), resource)
					rejected := create(`{"labels":{"Example.com/owner":"x"}}`)
					Expect(rejected.body["message"]).To(Equal("metadata.labels contains an invalid key"), "label prefixes stay lowercase")
				}
			})
		})

		Context("when an operator manages Permission Set and Service metadata", func() {
			// Scenario US3.1 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should return Permission Set labels and annotations on create, read, and list", example("agent-registration.metadata.permission-set"), func() {
				created := broker.expectAdmin(http.MethodPost, "/api/permission-sets", metadataPermissionSetBody("Repository read", broker.serviceID, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				want := map[string]any{"labels": stringMap(fixtures.SentinelLabels()), "annotations": stringMap(fixtures.SentinelAnnotations())}
				Expect(created.body["metadata"]).To(Equal(want))
				read := broker.expectAdmin(http.MethodGet, "/api/permission-sets/"+created.body["id"].(string), "", http.StatusOK)
				Expect(read.body["metadata"]).To(Equal(want))
				list := broker.expectAdmin(http.MethodGet, "/api/permission-sets", "", http.StatusOK)
				Expect(list.raw).To(ContainSubstring(`"metadata":{"labels":{"deployment":"local",`))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US3.2 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should clear Permission Set metadata on a PUT that omits it and advance updated_at", func() {
				created := broker.expectAdmin(http.MethodPost, "/api/permission-sets", metadataPermissionSetBody("Repository read", broker.serviceID, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				setID := id.MustParsePermissionSetID(created.body["id"].(string))
				before, err := broker.store.PermissionSets().Get(context.Background(), setID)
				Expect(err).NotTo(HaveOccurred())
				broker.telemetry.Logs.Reset()
				updated := broker.expectAdmin(http.MethodPut, "/api/permission-sets/"+setID.String(), metadataPermissionSetBody("Repository read", broker.serviceID, ""), http.StatusOK)
				Expect(updated.body).NotTo(HaveKey("metadata"))
				after, err := broker.store.PermissionSets().Get(context.Background(), setID)
				Expect(err).NotTo(HaveOccurred())
				Expect(after.ObjectMetadata.IsEmpty()).To(BeTrue())
				Expect(after.UpdatedAt).To(BeTemporally(">", before.UpdatedAt))
				Expect(broker.auditRecords("permissionset.permission_set.updated")).To(Equal(1))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US3.3 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should preserve Service metadata on an update that omits it", example("agent-registration.metadata.service"), func() {
				created := broker.expectAdmin(http.MethodPost, "/api/services", metadataServiceBody("Atlas", fixtures.SentinelMetadataJSON()), http.StatusCreated)
				path := "/api/services/" + created.body["id"].(string)
				updated := broker.expectAdmin(http.MethodPut, path, metadataServiceBody("Atlas renamed", ""), http.StatusOK)
				Expect(updated.body["display_name"]).To(Equal("Atlas renamed"))
				Expect(updated.body["metadata"]).To(Equal(created.body["metadata"]))
				Expect(broker.expectAdmin(http.MethodGet, path, "", http.StatusOK).body["metadata"]).To(Equal(created.body["metadata"]))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US3.4 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should replace whole Service metadata, clear it with {}, and reject null", func() {
				created := broker.expectAdmin(http.MethodPost, "/api/services", metadataServiceBody("Atlas", fixtures.SentinelMetadataJSON()), http.StatusCreated)
				path := "/api/services/" + created.body["id"].(string)
				replaced := broker.expectAdmin(http.MethodPut, path, metadataServiceBody("Atlas", `{"labels":{"tier":"gold"}}`), http.StatusOK)
				Expect(replaced.body["metadata"]).To(Equal(map[string]any{"labels": map[string]any{"tier": "gold"}}))
				rejected := broker.expectAdmin(http.MethodPut, path, metadataServiceBody("Atlas renamed", `null`), http.StatusBadRequest)
				Expect(rejected.body).To(Equal(map[string]any{"error": "validation failed", "message": "metadata must not be null"}))
				unchanged := broker.expectAdmin(http.MethodGet, path, "", http.StatusOK)
				Expect(unchanged.body["display_name"]).To(Equal("Atlas"))
				Expect(unchanged.body["metadata"]).To(Equal(replaced.body["metadata"]))
				cleared := broker.expectAdmin(http.MethodPut, path, metadataServiceBody("Atlas", `{}`), http.StatusOK)
				Expect(cleared.body).NotTo(HaveKey("metadata"))
				Expect(broker.expectAdmin(http.MethodGet, path, "", http.StatusOK).body).NotTo(HaveKey("metadata"))
			})
		})

		Context("when an operator manages Service Account metadata", func() {
			var jwt string

			BeforeEach(func() {
				jwt = fixtures.ServiceAccountTokenT1()
			})

			// Scenario US4.1 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should return Service Account labels and annotations on create, read, and list, but not on status", example("service-accounts.metadata.labels"), func() {
				random := rand.New(rand.NewPCG(4, 1))
				body := metadataServiceAccountBody("platform-triage-bot", jwt, helpers.ShuffledMetadataJSON(fixtures.SentinelLabels(), fixtures.SentinelAnnotations(), random))
				created := broker.expectAdmin(http.MethodPost, broker.serviceAccountsPath(""), body, http.StatusCreated)
				want := map[string]any{"labels": stringMap(fixtures.SentinelLabels()), "annotations": stringMap(fixtures.SentinelAnnotations())}
				Expect(created.body["metadata"]).To(Equal(want))
				Expect(created.raw).To(ContainSubstring(`"labels":{"deployment":"local","sentinel.example.com/zz-label-7f3a9c":"zz-label-value-7f3a9c","team.example.com/owner":"platform"}`))
				read := broker.expectAdmin(http.MethodGet, broker.serviceAccountsPath("/platform-triage-bot"), "", http.StatusOK)
				Expect(read.body["metadata"]).To(Equal(want))
				list := broker.expectAdmin(http.MethodGet, broker.serviceAccountsPath(""), "", http.StatusOK)
				Expect(list.raw).To(ContainSubstring(`"metadata":{"labels":{"deployment":"local",`))
				status := broker.expectAdmin(http.MethodGet, broker.serviceAccountsPath("/platform-triage-bot/status"), "", http.StatusOK)
				Expect(status.body).NotTo(HaveKey("metadata"))
				for _, reply := range []adminReply{created, read, list, status} {
					Expect(reply.raw).NotTo(ContainSubstring(jwt))
					Expect(reply.raw).NotTo(ContainSubstring(`"credential":`))
				}
				broker.expectNoSentinelLeaks()
			})

			// Scenario US4.2 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should keep Service Account metadata on an update that omits it", example("agent-registration.metadata.service-account"), func() {
				created := broker.expectAdmin(http.MethodPost, broker.serviceAccountsPath(""), metadataServiceAccountBody("platform-triage-bot", jwt, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				path := broker.serviceAccountsPath("/platform-triage-bot")
				unchanged := broker.adminRequestWithHeaders(http.MethodPut, path, `{"scopes":["read"]}`, map[string]string{"If-Match": `"1"`})
				Expect(unchanged.status).To(Equal(http.StatusOK), unchanged.raw)
				Expect(unchanged.header.Get("ETag")).To(Equal(`"1"`))
				Expect(unchanged.body["updated_at"]).To(Equal(created.body["updated_at"]))
				Expect(unchanged.body["metadata"]).To(Equal(created.body["metadata"]))
				widened := broker.adminRequestWithHeaders(http.MethodPut, path, `{"scopes":["read","write"]}`, map[string]string{"If-Match": `"1"`})
				Expect(widened.status).To(Equal(http.StatusOK), widened.raw)
				Expect(widened.header.Get("ETag")).To(Equal(`"2"`))
				Expect(widened.body["metadata"]).To(Equal(created.body["metadata"]))
				Expect(broker.expectAdmin(http.MethodGet, path, "", http.StatusOK).body["metadata"]).To(Equal(created.body["metadata"]))
				broker.expectNoSentinelLeaks()
			})

			// Scenario US4.3 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should replace whole Service Account metadata, audit it without values, clear it with {}, and reject null", func() {
				broker.expectAdmin(http.MethodPost, broker.serviceAccountsPath(""), metadataServiceAccountBody("platform-triage-bot", jwt, fixtures.SentinelMetadataJSON()), http.StatusCreated)
				path := broker.serviceAccountsPath("/platform-triage-bot")
				before := broker.storedServiceAccounts()[0]
				broker.telemetry.Logs.Reset()

				relabel := `{"scopes":["read"],"metadata":{"labels":{"environment":"` + fixtures.MetadataSentinelLabelValue + `"}}}`
				replaced := broker.adminRequestWithHeaders(http.MethodPut, path, relabel, map[string]string{"If-Match": `"1"`})

				Expect(replaced.status).To(Equal(http.StatusOK), replaced.raw)
				Expect(replaced.header.Get("ETag")).To(Equal(`"2"`))
				Expect(replaced.body["metadata"]).To(Equal(map[string]any{"labels": map[string]any{"environment": fixtures.MetadataSentinelLabelValue}}))
				after := broker.storedServiceAccounts()[0]
				Expect(after.UpdatedAt).To(BeTemporally(">", before.UpdatedAt))
				Expect(broker.storedCiphertext(after)).To(Equal(broker.storedCiphertext(before)), "the credential is not re-encrypted")
				records, err := broker.telemetry.Logs.Records()
				Expect(err).NotTo(HaveOccurred())
				var audit []map[string]any
				for _, record := range records {
					if event, _ := record["event"].(string); strings.HasPrefix(event, "service.service_account.") {
						audit = append(audit, record)
					}
				}
				Expect(audit).To(HaveLen(1))
				Expect(audit[0]).To(HaveKeyWithValue("event", "service.service_account.metadata_changed"))
				Expect(audit[0]).To(HaveKeyWithValue("changes", []any{"metadata"}))
				broker.expectNoSentinelLeaks()

				rejected := broker.expectAdmin(http.MethodPut, path, `{"scopes":["admin"],"metadata":null}`, http.StatusBadRequest)
				Expect(rejected.body).To(Equal(map[string]any{"error": "validation failed", "message": "metadata must not be null"}))
				unchanged := broker.expectAdmin(http.MethodGet, path, "", http.StatusOK)
				Expect(unchanged.header.Get("ETag")).To(Equal(`"2"`))
				Expect(unchanged.body["scopes"]).To(Equal([]any{"read"}))
				cleared := broker.expectAdmin(http.MethodPut, path, `{"scopes":["read"],"metadata":{}}`, http.StatusOK)
				Expect(cleared.body).NotTo(HaveKey("metadata"))
				Expect(broker.storedServiceAccounts()[0].ObjectMetadata.IsEmpty()).To(BeTrue())
				broker.expectNoSentinelLeaks()
			})

			// Scenario US4.4 from specs/20261127-093439-object-labels-annotations/spec.md
			It("should apply the shared metadata rules to Service Account writes and store nothing on refusal", func() {
				invalid := map[string]string{
					`{"labels":{"agenticidentitybroker.dev/tier":"gold"}}`:               "metadata.labels contains a reserved key",
					`{"labels":{"deployment":"local "}}`:                                 "metadata.labels contains an invalid value",
					fixtures.MetadataJSON(nil, fixtures.AnnotationsOfDecodedSize(65537)): "metadata.annotations exceeds 65536 bytes",
				}
				for metadata, message := range invalid {
					reply := broker.expectAdmin(http.MethodPost, broker.serviceAccountsPath(""), metadataServiceAccountBody("refused-bot", jwt, metadata), http.StatusBadRequest)
					Expect(reply.body).To(Equal(map[string]any{"error": "validation failed", "message": message}))
				}
				Expect(broker.storedServiceAccounts()).To(BeEmpty())
				Expect(broker.auditRecords("service.service_account.created")).To(BeZero())
				Expect(broker.auditRecords("service.service_account.credential_rejected")).To(BeZero())

				largest := fixtures.MetadataJSON(fixtures.LabelsOfCount(64), fixtures.EscapedAnnotationsOfDecodedSize(65536))
				created := broker.expectAdmin(http.MethodPost, broker.serviceAccountsPath(""), metadataServiceAccountBody("platform-triage-bot", jwt, largest), http.StatusCreated)
				Expect(len(metadataServiceAccountBody("platform-triage-bot", jwt, largest))).To(BeNumerically(">", 64<<10))
				Expect(created.body["metadata"].(map[string]any)["labels"]).To(HaveLen(64))

				path := broker.serviceAccountsPath("/platform-triage-bot")
				for metadata, message := range invalid {
					reply := broker.expectAdmin(http.MethodPut, path, `{"scopes":["admin"],"metadata":`+metadata+`}`, http.StatusBadRequest)
					Expect(reply.body["message"]).To(Equal(message))
				}
				stored := broker.storedServiceAccounts()
				Expect(stored).To(HaveLen(1))
				Expect(stored[0].Version).To(Equal(int64(1)))
				Expect(stored[0].Scopes).To(Equal([]string{"read"}))
				Expect(fixtures.DecodedMetadataSize(stored[0].ObjectMetadata.Annotations())).To(Equal(65536))
			})
		})
	})

	Context("when the involved resources carry metadata at runtime", func() {
		var annotated *metadataBroker

		BeforeEach(func() {
			broker = newClonedMetadataBroker()
			annotated = newClonedMetadataBroker()
			annotated.annotate()
		})

		// Scenario US3.5 from specs/20261127-093439-object-labels-annotations/spec.md
		It("should leave consent, token claims, approvals, and end-user responses unchanged by metadata", example("agent-registration.metadata.admin-only"), func() {
			plain := broker.runtimeJourney()
			withMetadata := annotated.runtimeJourney()
			Expect(plain).To(SatisfyAll(
				HaveKeyWithValue("consent detail", HaveKeyWithValue("status", http.StatusOK)),
				HaveKeyWithValue("consent decision", HaveKeyWithValue("status", BeElementOf(http.StatusOK, http.StatusCreated))),
				HaveKeyWithValue("token exchange", HaveKeyWithValue("status", http.StatusOK)),
				HaveKeyWithValue("approval", HaveKeyWithValue("status", http.StatusCreated)),
				HaveKeyWithValue("approval repeat", HaveKeyWithValue("status", http.StatusOK)),
			))
			Expect(withMetadata).To(Equal(plain))
			for _, b := range []*metadataBroker{broker, annotated} {
				for _, raw := range b.endUserBodies {
					Expect(raw).NotTo(ContainSubstring(`"metadata"`))
					for _, sentinel := range fixtures.MetadataSentinels() {
						Expect(raw).NotTo(ContainSubstring(sentinel))
					}
				}
				b.expectNoSentinelLeaks()
			}
			Expect(fact("end_user_metadata_written", broker.adminMetadata())).To(BeEmpty(), "end-user input wrote no metadata")
			Expect(annotated.adminMetadata()).To(HaveLen(3))
			for _, metadata := range annotated.adminMetadata() {
				Expect(metadata).To(Equal(map[string]any{"labels": stringMap(fixtures.SentinelLabels()), "annotations": stringMap(fixtures.SentinelAnnotations())}))
			}
		})
	})
})

func stringMap(source map[string]string) map[string]any {
	result := make(map[string]any, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// annotate stores sentinel metadata on the Agent, Service, and Permission Set
// that the runtime journey uses.
func (b *metadataBroker) annotate() {
	ctx := context.Background()
	metadata, err := model.NewObjectMetadata(fixtures.SentinelLabels(), fixtures.SentinelAnnotations())
	Expect(err).NotTo(HaveOccurred())
	agent, err := b.store.Agents().Get(ctx, b.agent.ID)
	Expect(err).NotTo(HaveOccurred())
	agent.ObjectMetadata = metadata
	Expect(b.store.Agents().Update(ctx, agent)).To(Succeed())
	service, err := b.store.Services().Get(ctx, b.serviceID)
	Expect(err).NotTo(HaveOccurred())
	service.ObjectMetadata, service.ObjectMetadataProvided = metadata, true
	Expect(b.store.Services().Update(ctx, service, nil)).To(Succeed())
	set, err := b.store.PermissionSets().Get(ctx, b.setID)
	Expect(err).NotTo(HaveOccurred())
	set.ObjectMetadata = metadata
	Expect(fixtures.UpdatePermissionSet(ctx, b.store, set)).To(Succeed())
}

// adminMetadata reads the metadata of the journey's resources through the Admin API.
func (b *metadataBroker) adminMetadata() []any {
	var found []any
	for _, path := range []string{"/api/agents/" + b.agent.ID.String(), "/api/services/" + b.serviceID.String(), "/api/permission-sets/" + b.setID.String()} {
		if metadata, ok := b.expectAdmin(http.MethodGet, path, "", http.StatusOK).body["metadata"]; ok {
			found = append(found, metadata)
		}
	}
	return found
}

// runtimeJourney consents, exchanges a token, and requests a tool approval,
// sending metadata through End-User inputs, and returns every outcome with
// run-specific identifiers and times removed.
func (b *metadataBroker) runtimeJourney() map[string]any {
	principal := fixtures.DefaultPrincipal().String()
	Expect(b.store.UserSessions().Create(context.Background(), fixtures.GitHubSessionForPrincipal(principal))).To(Succeed())
	read := func(method, path, body string, headers map[string]string) any {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		response, err := b.enduser.DirectRequest(method, path, principal, headers, reader)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = response.Body.Close() }()
		raw, err := io.ReadAll(response.Body)
		Expect(err).NotTo(HaveOccurred())
		b.endUserBodies = append(b.endUserBodies, string(raw))
		var value any
		Expect(json.Unmarshal(raw, &value)).To(Succeed(), string(raw))
		return map[string]any{"status": response.StatusCode, "body": b.normalize(value)}
	}
	jsonHeaders := map[string]string{"Content-Type": "application/json"}
	outcome := map[string]any{}
	outcome["consent list"] = read(http.MethodGet, "/api/consent/agents", "", nil)
	outcome["consent detail"] = read(http.MethodGet, "/api/consent/agents/"+b.agent.ID.String(), "", nil)
	grant := `{"granted_permission_sets":{"` + b.setID.String() + `":["` + b.serviceID.String() + `"]},"metadata":` + fixtures.SentinelMetadataJSON() + `}`
	outcome["consent decision"] = read(http.MethodPost, "/api/consent/agents/"+b.agent.ID.String()+"/grants", grant, jsonHeaders)
	outcome["grants"] = read(http.MethodGet, "/api/consent/agents/"+b.agent.ID.String()+"/grants", "", nil)
	form := proactiveExchangeForm(b.upstream, principal, b.agent)
	form.Set("metadata", fixtures.SentinelMetadataJSON())
	outcome["token exchange"] = read(http.MethodPost, "/oauth2/token", form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	var exchanged struct {
		ExpiresIn float64 `json:"expires_in"`
	}
	Expect(json.Unmarshal([]byte(b.endUserBodies[len(b.endUserBodies)-1]), &exchanged)).To(Succeed())
	Expect(exchanged.ExpiresIn).To(BeNumerically("~", time.Hour.Seconds(), 60), "the session's remaining lifetime, which each run measures separately")
	auth, err := helpers.NewApprovalRequestAuthFixture(b.upstream, b.agent.ID)
	Expect(err).NotTo(HaveOccurred())
	approval := helpers.CreateApprovalRequest{ToolName: "create_issue", Arguments: map[string]any{"repo": "acme/agents"}, Metadata: helpers.CreateApprovalMetadata{Description: "Create an issue"}}
	encoded, err := json.Marshal(approval)
	Expect(err).NotTo(HaveOccurred())
	headers := helpers.ApprovalCreateHeaders(subjectTokenFor(auth, principal), auth.ClientAssertion, auth.AgentID)
	headers["Content-Type"] = "application/json"
	outcome["approval"] = read(http.MethodPost, "/api/approvals", string(encoded), headers)
	outcome["approval repeat"] = read(http.MethodPost, "/api/approvals", string(encoded), headers)
	return outcome
}

var runtimeGeneratedID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

var runtimeVolatileKeys = map[string]bool{
	"id": true, "created_at": true, "updated_at": true, "createdAt": true, "updatedAt": true,
	"expires_at": true, "expiresAt": true, "valid_until": true, "validUntil": true,
	"approval_id": true, "approvalId": true, "grant_id": true, "grantId": true,
	"lastUsedAt": true, "last_used_at": true, "connectedAt": true, "connected_at": true,
	"expires_in": true,
}

func (b *metadataBroker) normalize(value any) any {
	switch value := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, item := range value {
			if runtimeVolatileKeys[key] {
				result[key] = "<volatile>"
				continue
			}
			result[key] = b.normalize(item)
		}
		return result
	case []any:
		result := make([]any, len(value))
		for i, item := range value {
			result[i] = b.normalize(item)
		}
		return result
	case string:
		if _, err := time.Parse(time.RFC3339, value); err == nil {
			return "<time>"
		}
		value = strings.ReplaceAll(value, b.agent.ID.String(), "<agent>")
		return runtimeGeneratedID.ReplaceAllStringFunc(value, func(match string) string {
			if match == b.serviceID.String() || match == b.setID.String() {
				return match
			}
			return "<generated>"
		})
	default:
		return value
	}
}
