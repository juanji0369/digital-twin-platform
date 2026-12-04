package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/app/internal/accounts"
	"github.com/juanji0369/digital-twin-platform/app/internal/audit"
	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/application"
	"github.com/juanji0369/digital-twin-platform/app/internal/configuration/domain"
	conf "github.com/juanji0369/digital-twin-platform/app/internal/configuration/infrastructure"
	"github.com/juanji0369/digital-twin-platform/app/internal/connectivity"
	"github.com/juanji0369/digital-twin-platform/app/internal/gatewayview"
	grpcapi "github.com/juanji0369/digital-twin-platform/app/internal/interfaces/grpc"
	"github.com/juanji0369/digital-twin-platform/app/internal/storage"
	"github.com/juanji0369/digital-twin-platform/internal/records"
	"github.com/juanji0369/digital-twin-platform/internal/testpostgres"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestGatewayManagementAndDraftState(t *testing.T) {
	events, err := storage.Open(t.Context(), testpostgres.URL(t), 7, 1000000, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer events.DB.Close()
	repo, err := conf.New(events.DB)
	if err != nil {
		t.Fatal(err)
	}
	auditing := audit.New(events, 3*time.Second)
	defer auditing.Close()
	queries := application.NewQueries(repo)
	sessions := connectivity.New(time.Second, auditing.PublishDevice, nil)
	receiver := gatewayview.NewReceiver(&sessions.Events, auditing)
	rpc := grpcapi.New(sessions, queries.GatewayDelta, receiver)
	configEvents := &domain.ConfigurationEvents{}
	configService := application.New(repo, configEvents, auditing.Publish)
	defer configService.Close()
	sessions.SubscribeConfiguration(configEvents)
	mux := http.NewServeMux()
	New(configService, sessions, auditing, testAccounts(t), events).Register(mux)
	request := func(method, path, body string, cookie *http.Cookie, want int, data any) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://example/api"+path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		if data != nil {
			if err := json.Unmarshal(w.Body.Bytes(), &struct{ Data any }{Data: data}); err != nil {
				t.Fatal(err)
			}
		}
		return w
	}
	request("POST", "/gateways", `{"gatewayId":"g1","name":"一号"}`, nil, 401, nil)
	request("POST", "/management/login", `{"username":"operator","password":"wrong-password"}`, nil, 401, nil)
	operator := request("POST", "/management/login", `{"username":"operator","password":"test-password"}`, nil, 200, nil).Result().Cookies()[0]
	var created, rotated map[string]string
	request("POST", "/gateways", `{"gatewayId":"g1","name":"一号"}`, operator, 200, &created)
	request("POST", "/gateways", `{"gatewayId":"g1","name":"重复"}`, operator, 409, nil)
	request("POST", "/gateways", `{"gatewayId":"g2","name":"二号"}`, operator, 200, nil)
	other := request("POST", "/management/login", `{"username":"operator","password":"test-password"}`, nil, 200, nil).Result().Cookies()[0]
	config2 := "/gateway/g2/config"
	const draftA = `{"name":"二号","gatewayId":"g2","reportInterval":1500,"devices":[]}`
	const draftB = `{"name":"二号","gatewayId":"g2","reportInterval":2300,"devices":[]}`
	var afterRead application.DraftView
	request("PUT", config2+"/draft", draftA, operator, 200, nil)
	request("PUT", config2+"/draft", draftB, other, 200, nil)
	var untouched domain.View
	request("GET", config2, "", operator, 200, &untouched)
	if untouched.Version != 0 {
		t.Fatal("draft changed published version")
	}
	request("POST", config2+"/publish", "", other, 200, nil)
	request("GET", config2+"/draft", "", operator, 200, &afterRead)
	if afterRead.HasDraft || afterRead.Version != 1 || afterRead.Config.ReportInterval != 2300 {
		t.Fatalf("published draft: %+v", afterRead)
	}
	request("PUT", config2+"/draft", draftB, operator, 200, nil)
	request("POST", config2+"/publish", "", operator, 200, nil)
	request("GET", config2+"/draft", "", operator, 200, &afterRead)
	if afterRead.HasDraft || afterRead.Version != 1 || afterRead.Config.ReportInterval != 2300 {
		t.Fatalf("unchanged draft after publish: %+v", afterRead)
	}
	request("POST", config2+"/publish", "", operator, 409, nil)
	const duplicateMQTT = `{
		"name":"二号","gatewayId":"g2","reportInterval":1000,"devices":[
			{"id":"mqtt-a","gatewayId":"g2","communication":[{"id":"client-a","protocol":"MQTT",
				"config":{"broker":"tcp://Broker.test:1883","clientId":"worker","timeout":1000},
				"subscriptions":[{"id":"p","config":{"topic":"a","payloadType":"json","valuePath":"$.value"}}]}]},
			{"id":"mqtt-b","gatewayId":"g2","communication":[{"id":"client-b","protocol":"MQTT",
				"config":{"broker":"mqtt://broker.test.:01883","clientId":"other-worker","timeout":1000},
				"subscriptions":[{"id":"p","config":{"topic":"b","payloadType":"json","valuePath":"$.value"}}]}]}
		]}`
	request("PUT", config2+"/draft", duplicateMQTT, operator, 200, nil)
	rejectedMQTT := request("POST", config2+"/publish", "", operator, 400, nil)
	if !strings.Contains(rejectedMQTT.Body.String(), "MQTT broker 端点重复") {
		t.Fatalf("unexpected MQTT validation result: %s", rejectedMQTT.Body)
	}
	request("GET", config2, "", operator, 200, &untouched)
	if untouched.Version != 1 || len(untouched.Config.Devices) != 0 {
		t.Fatalf("invalid MQTT draft affected published configuration: %+v", untouched)
	}
	request("PUT", config2+"/draft", strings.Replace(duplicateMQTT, "01883", "1884", 1), operator, 200, nil)
	request("POST", config2+"/publish", "", operator, 200, nil)

	request("POST", "/gateways/g1/token", "", nil, 401, nil)
	request("POST", "/gateways/g1/token", "", operator, 200, &rotated)
	if len(created["token"]) != 64 || len(rotated["token"]) != 64 || created["token"] == rotated["token"] {
		t.Fatal("invalid token rotation")
	}
	registered, err := repo.Registrations(t.Context())
	wantDigest := sha256.Sum256([]byte(rotated["token"]))
	if err != nil || len(registered) != 2 || registered[0].Digest != wantDigest {
		t.Fatalf("unexpected durable registration: %v", err)
	}
	var list records.Page[gatewayview.SummaryRow]
	request("GET", "/gateways?pageSize=10", "", operator, 200, &list)
	if len(list.Data) != 2 || list.Data[0].ID != "g1" || list.Data[0].Name != "一号" || list.Data[0].Status.Connection != "unknown" {
		t.Fatalf("unexpected visible gateways: %+v", list)
	}

	request("GET", "/gateways", "", operator, 400, nil)
	request("GET", "/gateways?keyword=二&pageSize=1", "", operator, 200, &list)
	if list.Total != 1 || len(list.Data) != 1 || list.Data[0].ID != "g2" {
		t.Fatalf("search results: %+v", list)
	}
	request("GET", "/gateways?pageSize=1&page=3", "", operator, 200, &list)
	if list.Page != 3 || list.Total != 2 || len(list.Data) != 0 {
		t.Fatalf("past last page: %+v", list)
	}
	config := "/gateway/g1/config"
	readDraft := func(method, body string, version float64, hasDraft bool) {
		t.Helper()
		var draft map[string]any
		request(method, config+"/draft", body, operator, 200, &draft)
		if (method == "PUT") != (draft["config"] == nil) || draft["version"] != version || draft["hasDraft"] != hasDraft {
			t.Fatalf("unexpected draft response: %+v", draft)
		}
	}
	readDraft("GET", "", 0, false)
	request("POST", config+"/publish", "", operator, 409, nil)
	draft := `{"name":"一号机组","gatewayId":"g1","reportInterval":500,"devices":[{"id":"d1","gatewayId":"g1","communication":[{"id":"c1","protocol":"TCP","config":{"deviceIp":"127.0.0.1","framing":{"mode":"fixedLength","frameLength":4,"maxFrameLength":5}},"subscriptions":[{"id":"p1","config":{"byteFrom":0,"byteTo":4,"dataType":"text","encoding":"utf-8"}}]}]}]}`
	readDraft("PUT", draft, 0, true)
	request("POST", config+"/publish", "", operator, 200, nil)
	readDraft("GET", "", 1, false)
	readDraft("PUT", `{"name":"一号机组","gatewayId":"g1","reportInterval":1000,"devices":[{"id":"d1","gatewayId":"g1","communication":[]}]}`, 1, true)
	rejected := request("POST", config+"/publish", "", operator, 400, nil)
	if !strings.Contains(rejected.Body.String(), "至少需要一个通信配置") {
		t.Fatalf("unexpected publish error: %s", rejected.Body)
	}
	readDraft("GET", "", 1, true)
	var published domain.View
	request("GET", config, "", operator, 200, &published)
	if published.Version != 1 || len(published.Config.Devices) != 1 || len(published.Config.Devices[0].Communication) != 1 {
		t.Fatalf("rejected publish modified the active configuration: %+v", published)
	}
	request("DELETE", config+"/draft", "", nil, 401, nil)
	var restored application.DraftView
	request("DELETE", config+"/draft", "", operator, 200, &restored)
	if restored.HasDraft || restored.Version != 1 || restored.Config.ReportInterval != 500 || len(restored.Config.Devices) != 1 || len(restored.Config.Devices[0].Communication) != 1 {
		t.Fatalf("draft discard did not restore the published configuration: %+v", restored)
	}
	readDraft("GET", "", 1, false)
	readDraft("DELETE", "", 1, false)
	request("POST", config+"/publish", "", operator, 409, nil)
	readDraft("PUT", draft, 1, true)

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	pb.RegisterGatewayServiceServer(server, rpc)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	conn, err := grpc.NewClient("passthrough:///bufconn", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := pb.NewGatewayServiceClient(conn)
	connect := func(token string) pb.GatewayService_SyncStatusClient {
		t.Helper()
		stream, err := client.SyncStatus(metadata.AppendToOutgoingContext(ctx, "gateway-id", "g1", "gateway-token", token))
		if err != nil {
			t.Fatal(err)
		}
		return stream
	}
	connectAtVersionOne := func(token string) pb.GatewayService_SyncStatusClient {
		t.Helper()
		stream := connect(token)
		if _, err := stream.Header(); err != nil {
			t.Fatal(err)
		}
		response, err := client.GetConfigDelta(metadata.AppendToOutgoingContext(ctx, "gateway-id", "g1", "gateway-token", token), &pb.ConfigReq{GatewayId: "g1", Timestamp: 1})
		if err != nil || response.GetVersion() != 1 {
			t.Fatalf("configuration: %v %v", response, err)
		}
		return stream
	}
	active := connectAtVersionOne(rotated["token"])
	var reissued map[string]string
	request("POST", "/gateways/g1/token", "", operator, 200, &reissued)
	if _, err := active.Recv(); err == nil || status.Code(err) == codes.DeadlineExceeded {
		t.Fatalf("rotation must close the active stream: %v", err)
	}
	if _, err := connect(rotated["token"]).Recv(); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("rotated token must be rejected: %v", err)
	}
	active = connectAtVersionOne(reissued["token"])

	request("DELETE", "/gateways/g1", "", nil, 401, nil)
	request("DELETE", "/gateways/g1", "", operator, 200, nil)
	request("DELETE", "/gateways/g1", "", operator, 404, nil)
	request("GET", config+"/draft", "", operator, 404, nil)
	request("GET", "/gateways?pageSize=10", "", operator, 200, &list)
	if len(list.Data) != 1 || list.Data[0].ID != "g2" || sessions.View("g1") != nil {
		t.Fatalf("unexpected gateways after deletion: %+v", list)
	}
	if _, err := active.Recv(); err == nil || status.Code(err) == codes.DeadlineExceeded {
		t.Fatalf("deletion must close the active stream: %v", err)
	}
	request("POST", "/gateways", `{"gatewayId":"g1","name":"重新登记"}`, operator, 200, nil)
	request("GET", "/gateways?pageSize=10", "", operator, 200, &list)
	if len(list.Data) != 2 || list.Data[0].Name != "重新登记" {
		t.Fatalf("unexpected re-registered gateway: %+v", list)
	}
	if _, err := connect(reissued["token"]).Recv(); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("deleted token must be rejected after registration: %v", err)
	}
	v, _, err := repo.Current(t.Context(), "g1")
	if err != nil || v.Version != 0 || v.Config.ReportInterval != 1000 || len(v.Config.Devices) != 0 {
		t.Fatalf("expected fresh configuration after registration: %+v, %v", v, err)
	}
	readDraft("GET", "", 0, false)
	auditing.Close()
	trace, err := events.Events(t.Context(), records.Filter{From: 1, To: uint64(time.Now().Add(time.Minute).UnixMilli()), Gateway: "g1", Size: 1000})
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]bool{}
	for _, e := range trace.Data {
		types[e.Type] = true
		if strings.Contains(string(e.Details), reissued["token"]) {
			t.Fatal("unexpected token in audit")
		}
		if e.Type == "config.publish" {
			var details struct{ ChangedPaths []string }
			if err := json.Unmarshal(e.Details, &details); err != nil || !slices.Contains(details.ChangedPaths, "name") {
				t.Fatalf("publish details: %s", e.Details)
			}
		}
	}
	for _, kind := range []string{"gateway.create", "gateway.rotateToken", "gateway.delete", "config.publish"} {
		if !types[kind] {
			t.Fatalf("missing %s", kind)
		}
	}
	if types["app.operation"] || types["config.draft.saved"] || types["config.draft.discarded"] {
		t.Fatal("冗余的管理审计事件")
	}
	drafts := map[string]string{}
	responses := map[string]int{}
	for _, event := range trace.Data {
		var d struct {
			RequestID, Path, Method string
			StatusCode              int
		}
		if err := json.Unmarshal(event.Details, &d); err != nil {
			t.Fatal(err)
		}
		switch event.Type {
		case "api.req":
			if d.Path == "/api/gateway/g1/config/draft" && (d.Method == "PUT" || d.Method == "DELETE") {
				drafts[d.RequestID] = d.Method
			}
		case "api.resp":
			responses[d.RequestID] = d.StatusCode
		}
	}
	counts := map[string]map[int]int{"PUT": {}, "DELETE": {}}
	for id, method := range drafts {
		if id == "" || responses[id] == 0 {
			t.Fatalf("草稿审计缺少请求或响应关联 %q", id)
		}
		counts[method][responses[id]]++
	}
	if counts["PUT"][200] == 0 || counts["DELETE"][200] == 0 || counts["DELETE"][401] == 0 {
		t.Fatalf("草稿审计覆盖不足: %+v", counts)
	}

}

func testAccounts(t *testing.T) *accounts.Store {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users, err := accounts.New("operator", string(hash), strings.Repeat("t", 32))
	if err != nil {
		t.Fatal(err)
	}

	return users
}
