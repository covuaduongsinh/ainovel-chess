# Thiết kế prompt cache: phối hợp ba tầng litellm / agentcore / ainovel

> Đây là tài liệu giảng giải: trình bày cách chúng tôi thiết kế cache prompt LLM đầu cuối
> (prompt caching) trên ba repository cộng tác, gồm nguyên lý thiết kế, ca điều tra thật và vị trí mã nguồn để đối chiếu.
>
> - **litellm** —— cổng LLM: dịch giao thức và khai báo năng lực
> - **agentcore** —— framework Agent: đặt điểm cache và danh tính cache
> - **ainovel-cli** —— tầng ứng dụng: đấu nối bằng một dòng cấu hình (codebot tương tự)

---

## 1. Vì sao đáng làm: mô hình chi phí và một ca thật

Request của hệ Agent có đặc điểm cấu trúc: **mỗi lượt request đều mang toàn bộ lịch sử**. Một vòng lặp công cụ 30 lượt
thì thân request lượt 30 chứa mọi tin nhắn của 29 lượt trước. Không cache thì cùng những byte tiền tố đó bị tính tiền lặp đi lặp lại.

Giá cache của hai nhà cung cấp lớn (lấy Anthropic làm ví dụ):

| Hạng mục | So với giá đầu vào thường |
|---|---|
| Ghi cache (TTL 5 phút) | 1.25x |
| Ghi cache (TTL 1 giờ) | 2x |
| **Đọc cache** | **0.1x (tiết kiệm 90%)** |

Ca thật: một lần sinh tiểu thuyết 33 chương đốt mất $58, phân tích `meta/usage.json` về sau phát hiện
**tỷ lệ trúng cache tổng chỉ 8.5%** (coordinator chỉ 2.7%, architect bằng 0). So từng request theo
chuỗi usage (input vs cache_read) thì định vị ra ba nguyên nhân gốc:

1. **Byte của tools bị rung**: Description/Schema của công cụ subagent được dựng lại mỗi lượt bằng cách lặp trực tiếp Go map,
   thứ tự ngẫu nhiên → thân request khác lượt trước ngay từ byte 0 → cache tiền tố mất hiệu lực toàn bộ;
2. **Không có route affinity**: hệ OpenAI không truyền `prompt_cache_key`, request giống hệt từng byte vẫn có thể bị
   cân bằng tải sang instance không có cache (bằng chứng: trong 33 phiên, request đầu giống hệt byte chỉ trúng 12);
3. **Hệ Claude không có breakpoint**: Anthropic là cache tường minh, không đặt breakpoint `cache_control` = hoàn toàn không cache.

Ba nguyên nhân này lần lượt ứng với ba khối thiết kế bên dưới: **kỷ luật ổn định tiền tố**, **danh tính cache**, **điều phối breakpoint**.

---

## 2. Kiến thức nền: mô hình tư duy của hai giao thức cache

### 2.1 OpenAI: cache tiền tố tự động (ngầm)

- Phía server tự cache tiền tố đạt độ dài tối thiểu của mô hình, client không cần khai báo breakpoint;
- Request có thể mang `prompt_cache_key` (trường chính thức) để làm **route affinity** — request cùng key cố rơi vào
  cùng một shard cache;
- usage báo lượng trúng qua `cached_tokens`; lượng ghi cache có báo riêng hay không tùy mô hình.

Bản chính thức GPT-5.6 trở đi hỗ trợ breakpoint tường minh, mô hình sớm hơn chỉ có cache tự động; endpoint tương thích có thể còn khác.
Dự án hiện mặc định dùng cache tự động để tránh gửi tham số tường minh không áp dụng được, xem §7.3.
Khác biệt giao thức và mô hình cụ thể xem [tài liệu cache chính thức của OpenAI](https://developers.openai.com/api/docs/guides/prompt-caching).

### 2.2 Anthropic: breakpoint tường minh (cache_control)

- Client đặt breakpoint `cache_control` trên khối nội dung, **breakpoint bao phủ mọi thứ trước nó**
  (thứ tự cố định tools → system → messages);
- Mỗi request **tối đa 4 breakpoint**;
- Giá ghi 1.25x (5m) / 2x (1h), giá đọc 0.1x;
- `cache_control` **không được đặt lên khối thinking** (bị từ chối 400).

### 2.3 Tiền đề chung

Dù ngầm hay tường minh, cache chỉ nhận **tiền tố bằng nhau ở mức byte**. Nên nền móng của mọi thiết kế là một câu:

> **Xếp cả request theo tần suất thay đổi từ thấp đến cao: thứ tĩnh đặt đầu, thứ động đặt cuối,
> và lịch sử đã gửi không được đổi dù một byte.**

---

## 3. Kiến trúc tổng thể: phân công ba tầng

```
┌────────────────────────────────────────────────────────┐
│ Tầng ứng dụng (ainovel-cli / codebot)                    │
│   quyết định "danh tính cache" lấy giá trị gì:           │
│   mỗi sách một gốc, mỗi vai một tên                      │
│   chi phí đấu nối = hai dòng cấu hình mỗi agent          │
├────────────────────────────────────────────────────────┤
│ agentcore (framework Agent)                              │
│   quyết định "đặt breakpoint ở đâu, khi nào dẫn xuất key":│
│   sàn system + ngọn trượt ở tin cuối; spawn nối #seq;    │
│   chặn theo năng lực provider, không hỗ trợ thì bỏ êm    │
├────────────────────────────────────────────────────────┤
│ litellm (cổng LLM)                                       │
│   dịch giao thức thuần: cache_control ↔ trường từng hãng,│
│   chuyển tiếp prompt_cache_key, khai báo Capabilities    │
│   không đưa ra quyết định "có nên cache" nào             │
└────────────────────────────────────────────────────────┘
```

Nguyên tắc cắt: **litellm chỉ trả lời "endpoint này hỗ trợ gì", agentcore chỉ trả lời "điểm cache đặt ở đâu",
tầng ứng dụng chỉ trả lời "danh tính là gì"**. Mỗi tầng test riêng được, đổi ứng dụng khác (codebot dùng lại cùng bộ
agentcore/litellm) không phải viết lại logic cache.

---

## 4. Nền tảng: ba kỷ luật giữ byte tiền tố ổn định

Tiền đề của lợi ích cache là byte tiền tố ổn định. Ba kỷ luật, mỗi cái ứng với một sự cố thật.

### Kỷ luật một: serialize tools phải tất định về byte

Sự cố: công cụ `subagent` nhúng danh sách agent đã đăng ký vào Description/Schema của chính nó, mà danh sách đến từ
việc lặp Go map — mỗi lần gọi thứ tự ngẫu nhiên, byte của tools đổi mỗi lượt, nên tỷ lệ trúng của coordinator chỉ 2.7%.
(Đội Claude Code cũng từng dính đúng lỗi này: cả fleet của họ từng vì thế mà trả thêm 10.2% phí ghi cache.)

Sửa (agentcore `subagent/subagent.go`):

```go
// sortedAgentNames returns registered agent names in deterministic order.
// Description and Schema are rebuilt on every LLM call; iterating the map
// directly would shuffle their bytes across requests and defeat provider
// prefix caching (tools serialize into the cached prompt prefix).
func (t *Tool) sortedAgentNames() []string {
	return slices.Sorted(maps.Keys(t.agents))
}
```

> Dạng tổng quát của bài học: **mọi tập hợp đi vào thân request đều phải sắp xếp trước khi serialize**. Việc ngẫu nhiên hóa
> khi lặp map của Go giấu bug này rất sâu — chức năng hoàn toàn bình thường, chỉ hóa đơn là không.

### Kỷ luật hai: lịch sử phải append-only (nén thì phải "commit")

Sự cố: chiến lược nén ngữ cảnh của writer là "chiếu" (mỗi lần gọi viết lại tạm view lịch sử nhưng không ghi về
đường cơ sở). Một khi vượt ngưỡng, **lượt nào cũng viết lại cả tiền tố** → lượt nào cũng miss.

Sửa: commit sau khi chiếu (`CommitOnProject: true`), để việc viết lại chỉ xảy ra một lần, sau đó trở lại
append-only cho tới lần vượt ngưỡng kế tiếp.

> Dạng tổng quát: nén ngữ cảnh là **một lần đứt gãy có kế hoạch** (đặt lại tiền tố, trả giá đầy một lần),
> điều này không sao; thứ không chấp nhận được là **lượt nào cũng đứt**. Nén thì hoặc không làm, hoặc làm xong phải cố định lại.

### Kỷ luật ba: nội dung động đẩy xuống đuôi

Thứ thay đổi mỗi lượt (phong bì trạng thái thế giới, lời nhắc mỗi lượt, kết quả công cụ mới nhất) chỉ được phép
**nối vào đuôi tin nhắn**, tuyệt đối không quay lại sửa phần giữa. Phong bì `novel_context` của ainovel được thiết kế nối đuôi —
nó đổi mỗi chương, nhưng việc đổi đó không ảnh hưởng cache của hàng trăm nghìn token phía trước.

---

## 5. Danh tính cache: mỗi sách một gốc, mỗi vai một tên, mỗi phiên một key

`prompt_cache_key` của hệ OpenAI giải quyết **bài toán định tuyến**: request giống hệt byte mà bị cân bằng tải sang
instance khác thì vẫn miss. Mục tiêu thiết kế key là "request cùng một dòng cache luôn mang cùng một key".

Danh tính ba cấp của chúng tôi (ainovel `internal/agents/build.go`):

```go
// promptCacheBase dẫn xuất hash ngắn ổn định từ thư mục sách làm tiền tố danh tính prompt cache: cùng một sách
// qua các lần khởi động lại vẫn chung bucket định tuyến, và không lộ đường dẫn cục bộ cho provider. Hậu tố vai do bên gọi nối,
// subagent mỗi lần spawn còn nối thêm "#seq" (mỗi phiên một key).
func promptCacheBase(bookDir string) string {
	sum := sha256.Sum256([]byte(bookDir))
	return "nvl-" + hex.EncodeToString(sum[:6])
}
```

Đấu nối ở tầng ứng dụng chỉ là hai dòng mỗi agent:

```go
writer := subagent.Config{
	// ...
	CacheLastMessage: "ephemeral",                // công tắc breakpoint Claude (xem §6)
	PromptCacheKey:   cacheBase + "-writer",      // danh tính định tuyến OpenAI (cấp vai)
}
// coordinator (Agent cấp cao nhất) tương tự:
agentcore.WithCacheLastMessage("ephemeral"),
agentcore.WithPromptCacheKey(cacheBase+"-coordinator"),
```

Cấp thứ ba (cấp phiên) do agentcore tự dẫn xuất — mỗi lần spawn là một phiên mới, tức một
dòng cache mới (agentcore `subagent/subagent.go`):

```go
runSeq := t.runSeq.Add(1)

// One conversation, one cache key: suffix the per-run sequence so each
// spawn forms its own cache lineage instead of piling every run of this
// agent into a single routing bucket.
promptCacheKey := cfg.PromptCacheKey
if promptCacheKey != "" {
	promptCacheKey = fmt.Sprintf("%s#%d", promptCacheKey, runSeq)
}
```

Hình dạng cuối: `nvl-a1b2c3-writer#17` = phiên của cuốn sách này, vai writer, lần spawn thứ 17.

> Vì sao không dùng một key toàn cục? Các phiên khác nhau có tiền tố khác nhau, trộn chung một bucket sẽ pha loãng lượt trúng.
> Vì sao không kèm timestamp/số ngẫu nhiên? key phải **ổn định xuyên request**, trong một phiên lượt nào cũng giống nhau.

Thiết kế tương ứng của codebot: ngữ nghĩa key = SessionID (đổi phiên = đổi dòng), teammate nối thêm hậu tố
tên, host tái sử dụng cùng instance Agent khi đổi phiên thì gọi `Agent.SetPromptCacheKey` để trỏ lại danh tính.

---

## 6. Điều phối breakpoint Claude: sàn + ngọn trượt

Anthropic không đặt breakpoint = không cache gì. Phân bổ ngân sách của chúng tôi (tối đa 4 breakpoint/request):

```
[tools][system ←breakpoint ① "sàn"][...tin nhắn lịch sử...][tin mới nhất ←breakpoint ② "ngọn trượt"]
```

### 6.1 Sàn (floor): ghim tiền tố tĩnh

system prompt là khối tĩnh lớn nhất. Cho nó một breakpoint riêng để bảo đảm **khi phiên mới / cache phần đuôi bị đẩy ra,
ít nhất tiền tố system+tools vẫn đọc từ cache** (agentcore `loop.go`):

```go
} else if agentCtx.SystemPrompt != "" {
	m := SystemMsg(agentCtx.SystemPrompt)
	if config.CacheLastMessage != "" {
		// Cache floor: pin the static system prompt with its own
		// breakpoint so a fresh session — or a turn whose tail entry was
		// evicted — still reads the system+tools prefix from cache.
		m.Metadata = map[string]any{"cache_control": config.CacheLastMessage}
	}
	prefix = append(prefix, m)
}
```

### 6.2 Ngọn trượt (rolling tip): mỗi lượt đẩy vùng phủ tiến lên

Đặt một breakpoint ở **tin nhắn không phải system cuối cùng**. Trong vòng lặp công cụ, mỗi lần gọi LLM sẽ ghi một mục
cache phủ tới tool_use+tool_result mới nhất, lượt sau đọc thẳng, không phải truyền lại:

```go
// markLastMessageForCache returns a copy of messages with cache_control attached
// to the metadata of the last non-system message. System messages are skipped so
// trailing per-turn reminders (which change every turn) don't end up carrying
// the breakpoint.
func markLastMessageForCache(messages []Message, cacheControl string) []Message {
	idx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != RoleSystem {
			idx = i
			break
		}
	}
	// ...
}
```

Chú ý bỏ qua system reminder ở đuôi: nó đổi mỗi lượt, đặt breakpoint lên nó đồng nghĩa mỗi lượt ghi một mục
cache không bao giờ được dùng lại.

### 6.3 Ngữ nghĩa khối cuối: một tin nhắn chỉ tiêu một breakpoint

Ngữ nghĩa `cache_control` cấp tin nhắn là "ghi một breakpoint sau tin này". Khi dịch xuống cấp khối chỉ được
đặt lên **khối cache được cuối cùng** — đánh dấu mọi khối sẽ đốt sạch ngân sách 4 breakpoint; mà Anthropic
từ chối khối thinking mang `cache_control`, nên quét từ đuôi và bỏ qua reasoning
(agentcore `llm/litellm.go`):

```go
if cache != nil {
	// Anthropic rejects cache_control on thinking blocks — land the
	// breakpoint on the last cacheable block instead.
	for i := len(blocks) - 1; i >= 0; i-- {
		if _, isReasoning := blocks[i].(litellm.ReasoningBlock); isReasoning {
			continue
		}
		blocks[i] = withBlockCache(blocks[i], cache)
		break
	}
}
```

### 6.4 Đường ống TTL

Giá trị cấu hình quy ước là chuỗi `"type[:ttl]"`, ví dụ `"ephemeral"` (mặc định 5m) hoặc `"ephemeral:1h"`:

```go
func cacheControlFromMetadata(metadata map[string]any) *litellm.CacheControl {
	value, _ := metadata["cache_control"].(string)
	if value == "" {
		return nil
	}
	if typ, ttl, ok := strings.Cut(value, ":"); ok {
		return &litellm.CacheControl{Type: typ, TTL: ttl}
	}
	return &litellm.CacheControl{Type: value}
}
```

Có nên lên 1h hay không thì để số liệu nói: giá ghi tăng từ 1.25x lên 2x, chỉ khi đo thực tế khoảng cách giữa các lần gọi thường vượt 5 phút
mới đáng (chúng tôi đo coordinator có khoảng cách trung vị 172s nên không lên).

---

## 7. Gửi an toàn: chặn theo năng lực + nhận diện endpoint chính thức

### 7.1 Chặn theo năng lực: trường không được hỗ trợ thì không gửi

Các provider của litellm **kiểm tra nghiêm ngặt** `ProviderOptions` (khóa lạ là báo lỗi ngay), nên
agentcore chặn theo khai báo năng lực trước khi gửi (agentcore `llm/litellm.go`):

```go
// Prompt-cache routing identity. Capability-gated: litellm providers
// validate provider options strictly, so an unsupported key must be
// dropped here rather than rejected there.
if callCfg.PromptCacheKey != "" && caps.Cache.PromptKey == litellm.SupportYes {
	req.ProviderOptions["prompt_cache_key"] = callCfg.PromptCacheKey
}
```

### 7.2 Nhận diện endpoint chính thức: hệ sinh thái tương thích không có hợp đồng cho trường lạ

`prompt_cache_key` là trường chính thức của OpenAI, nhưng hành vi của các endpoint "tương thích OpenAI" không có hợp đồng thống nhất nào.
Kiểm chứng qua mạng (2026-07):

- **Endpoint nghiêm ngặt từ chối thẳng**: Groq, Cerebras, Volcano Engine, Fireworks trả 400/422 với trường này
  (Zed #36215, OpenClaw #48155 đều vì thế mà chuyển sang gửi có điều kiện);
- **Trạm trung chuyển kiểu đóng gói lại thì bỏ âm thầm**: đường không pass-through của one-api/new-api/sub2api parse thân request vào
  struct rồi re-marshal, trường lạ biến mất không tiếng động (gửi cũng như không);
- **Endpoint dễ dãi bỏ qua**: Ollama, vLLM bản hiện tại, MiniMax.

Vì vậy khai báo năng lực của provider openai trong litellm quyết định **động** theo BaseURL
(litellm `provider/openai/capabilities.go`):

```go
// promptCacheParamsSupport reports whether this endpoint is trusted to accept
// OpenAI's prompt cache params (prompt_cache_key / prompt_cache_retention).
// Only the official endpoint guarantees the field contract.
func (p *Provider) promptCacheParamsSupport() litellm.Support {
	if p.cfg.PromptCacheParams || isOfficialBaseURL(p.cfg.BaseURL) {
		return litellm.SupportYes
	}
	return litellm.SupportUnknown
}

func isOfficialBaseURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.openai.com")
}
```

`api.openai.com` chính thức → `SupportYes` (gửi); BaseURL bên thứ ba → `SupportUnknown`
(chốt chặn ở §7.1 tự không gửi, **mặc định không bao giờ làm nổ endpoint nào**); người dùng đã xác nhận trạm trung chuyển của mình pass-through nguyên vẹn
thì opt-in tường minh trong cấu hình provider:

```jsonc
"my-relay": {
  "type": "openai",
  "base_url": "https://relay.example.com/v1",
  "extra": { "prompt_cache_params": true }   // tôi xác nhận trạm này pass-through thân request
}
```

> Vì sao công tắc đặt ở tầng năng lực của litellm chứ không ở cấu hình ứng dụng? Vì `/model` đổi provider lúc chạy
> sẽ đổi client, khai báo năng lực tự đổi theo client; phán định lúc dựng ứng dụng không phủ được việc đổi lúc chạy.

### 7.3 Breakpoint tường minh xử lý theo client thực tế

`litellm v1.8.11` chuyển `cache_control` trên tin nhắn OpenAI thành `prompt_cache_breakpoint`,
nhưng không phân biệt hỗ trợ theo mô hình cụ thể, một số mô hình/trạm trung chuyển trả `invalid_parameter` (#141);
`tool_result` kèm breakpoint của Responses còn bị từ chối ngay tại chỗ (#142).

Do đó `internal/bootstrap/models_cache.go` gỡ loại metadata tin nhắn này ở biên request của client OpenAI,
giữ cache tự động và `prompt_cache_key` được chặn theo §7.1–7.2. Lịch sử tin nhắn và metadata khác giữ nguyên,
Anthropic / OpenRouter tiếp tục gửi `cache_control` nguyên sinh.

`CacheLastMessage` của Worker luôn giữ `ephemeral`, không còn bật tắt cố định theo provider lúc khởi động.
Nhờ vậy `/model`, cập nhật cấu hình và fallback sang OpenAI không mang theo breakpoint không tương thích, đổi về Anthropic cũng khôi phục được cache tường minh.
`extra.prompt_cache_params` vẫn chỉ kiểm soát việc chuyển tiếp các tham số như khóa định tuyến OpenAI, không được suy ra rằng mô hình hỗ trợ breakpoint tường minh.

---

## 8. Quan sát: phát hiện đứt chuỗi cache

Cache là "chức năng vô hình" — hỏng không báo lỗi, chỉ đắt lên. Nên phải quan sát (học theo
promptCacheBreakDetection của Claude Code, làm bản gọn).

Tiêu chí phán định (ainovel `internal/host/usage.go`):

```go
// trong cùng một phiên (role+task): tiền tố không ngắn đi, mà lượng trúng giảm >5% so với lần trước và mức giảm ≥2000 tokens
broke := prevPrefix > 0 && prefix >= prevPrefix &&
	float64(u.CacheRead) < float64(prevRead)*cacheBreakKeepRatio &&
	prevRead-u.CacheRead >= cacheBreakMinDropTokens
```

Bốn thiết kế then chốt, mỗi cái ứng với một loại báo nhầm:

| Thiết kế | Loại báo nhầm được phòng |
|---|---|
| **Hai ngưỡng** (tương đối 5% và tuyệt đối 2000) | Chỉ ngưỡng tương đối thì bị nhiễu tiền tố nhỏ nhấn chìm; chỉ ngưỡng tuyệt đối thì lọt thoái hóa tiền tố lớn |
| **Đường cơ sở đi theo phiên (role+task)** | Chiều phát hiện phải khớp độ mịn phiên của `prompt_cache_key` (`#seq`); so theo role xuyên phiên sẽ báo nhầm khi "phiên trước rất ngắn, request đầu của phiên mới tiền tố lại dài hơn" (lỗ hổng thật do Codex review bắt được) |
| **Tiền tố ngắn đi = đặt lại hợp lệ** | Nén ngữ cảnh là đứt gãy có kế hoạch, đặt lại đường cơ sở, không cảnh báo |
| **replay không phát hiện** | Phát lại lịch sử lúc khởi động sẽ làm các đứt gãy cũ thành cảnh báo mới |

Khi cảnh báo, gợi ý quy nguyên nhân theo khoảng cách thời gian: cách >1h → nghi TTL 1h hết hạn; >5m → nghi TTL 5m hết hạn;
rất ngắn → nghi server đẩy ra / trôi định tuyến (**trạm trung chuyển luân phiên tài khoản upstream là nguyên nhân phổ biến nhất**). Số đếm được lưu bền vào
`usage.json` và hiển thị ở dòng "đứt chuỗi" của bảng cache trong TUI.

---

## 9. Vạch đỏ chốt khóa: nguyên tắc đơn điệu trong phiên

Một ràng buộc cấp hiến pháp cho mọi tính năng tương lai:

> **Mọi đại lượng đi vào tiền tố cache (system prompt, tools, tham số thinking, tham số lấy mẫu)
> phải được đóng băng sau lần tính đầu trong phiên — thà cũ còn hơn làm vỡ cache.**

Ví dụ: tính năng kiểu "chỉnh cường độ thinking lúc chạy", nếu để cường độ mới tác động ngay lên phiên đang chạy,
thì mỗi lần chỉnh là viết lại tiền tố, vô hiệu toàn bộ cache. Cách đúng là giá trị mới chỉ áp dụng cho **phiên spawn mới**.
Khi review bất kỳ yêu cầu "X chỉnh được lúc chạy", câu hỏi đầu tiên luôn là: X có nằm trong tiền tố cache không?

---

## 10. Ngộ nhận thường gặp và trần giới hạn

1. **`cache_write` của OpenAI luôn bằng 0 là bình thường** — API không báo lượng ghi, đừng tra như bug.
2. **Trần của trạm trung chuyển**: nếu trạm luân phiên nhiều tài khoản upstream, client ổn định byte đến mấy vẫn miss (cache của tài khoản A
   không nhìn thấy từ tài khoản B). Điều này giải thích bí ẩn "request giống hệt byte chỉ trúng 12/33".
   **Đây không phải vấn đề client giải quyết được** — số liệu của đội Claude Code cũng cho thấy khoảng chín phần mười ca "client không đổi
   mà vẫn đứt" là do phía server.
3. **Tiêu chí kiểm chứng**: JSONL phiên không chứa system prompt và thân request đầy đủ, **chuỗi usage từng request
   (input vs cache_read) mới là tiêu chuẩn vàng để chẩn đoán**. Một dấu vân tay hữu dụng: nếu lượng trúng ghim đúng vào
   "số token system prompt làm tròn xuống bội 128", nghĩa là chỉ đoạn system trúng, đoạn tin nhắn miss toàn bộ.
4. **Hạch toán lợi ích**: giá đọc 0.1x, giá ghi 1.25x, nghĩa là một mục cache chỉ cần được đọc 1 lần là hoàn vốn.
   Các endpoint cache tường minh như Anthropic tái dùng được các breakpoint này trong phiên nhiều lượt, nên `CacheLastMessage` của Worker bật mặc định.
   Request OpenAI bị gỡ breakpoint tường minh ở biên client thực tế, dùng cache tự động, tránh vấn đề tương thích #141 / #142 (xem §7.3).

---

## 11. Tra nhanh cách đấu nối

**ainovel-cli** (đã tích hợp sẵn): mỗi agent cấu hình `CacheLastMessage: "ephemeral"` +
`PromptCacheKey: promptCacheBase(bookDir) + "-<role>"`, còn lại tự động. Client Chat / Responses của OpenAI
gỡ breakpoint tường minh, `prompt_cache_key` vẫn gửi theo năng lực endpoint; Anthropic / OpenRouter giữ cache tường minh.

**codebot** (đã tích hợp sẵn): key = SessionID; khi `Reset`/`SwitchSession` thì
`agent.SetPromptCacheKey(newSessionID)`; teammate dùng `sessionID + "-" + name`.

Danh sách tối thiểu để **ứng dụng mới đấu agentcore**:

```go
agentcore.NewAgent(
	agentcore.WithCacheLastMessage("ephemeral"),   // breakpoint Claude: sàn + ngọn trượt
	agentcore.WithPromptCacheKey(stableIdentity),  // định tuyến OpenAI: ổn định, duy nhất mỗi phiên
	// ...
)
```

Cộng thêm ba câu tự hỏi (ứng với ba kỷ luật):

1. Serialize tools của tôi đã tất định về byte chưa? (các tập hợp đã sắp xếp chưa)
2. Lịch sử của tôi có append-only không? (nén có commit không)
3. Nội dung đổi mỗi lượt của tôi có đều nằm ở đuôi không?

---

## 12. Danh sách kinh nghiệm cho người học

- Bản chất của tối ưu cache là **kỷ luật byte**, không phải chỉnh tham số: bảo đảm tiền tố ổn định trước, rồi mới bàn key và breakpoint.
- Chẩn đoán luôn bắt đầu từ **chuỗi usage từng request**, đừng đoán từ mã.
- Ngẫu nhiên hóa lặp map của Go + serialize thân request = sát thủ cache kín nhất, test chức năng không bao giờ phát hiện được.
- "Tương thích OpenAI" là từ marketing, không phải hợp đồng: trước khi gửi trường chính thức tới endpoint bên thứ ba, tìm bằng chứng trực tiếp
  (mã nguồn/issue/cách sửa đã triển khai của client cùng loại), "thường sẽ bỏ qua" là suy đoán nguy hiểm.
- Quan sát phải ưu tiên chống báo nhầm: chiều phát hiện phải khớp độ mịn của dòng cache; thà bỏ sót còn hơn báo nhầm,
  nếu không cảnh báo sẽ sớm bị phớt lờ.
- Tiêu chuẩn kiểm tra việc phân tầng: đổi sang ứng dụng khác (codebot) đấu vào thì logic cache không phải viết lại dòng nào.

---

### Phụ lục: chỉ mục mã nguồn

| Chủ đề | Vị trí |
|---|---|
| Sắp xếp tất định tools | agentcore `subagent/subagent.go` `sortedAgentNames` |
| Dẫn xuất key cấp phiên (#seq) | agentcore `subagent/subagent.go` `runAgent` |
| Sàn system + ngọn trượt | agentcore `loop.go` `callLLM` / `markLastMessageForCache` |
| Breakpoint khối cuối + bỏ thinking | agentcore `llm/litellm.go` `convertAgentBlocks` |
| Parse TTL ("ephemeral:1h") | agentcore `llm/litellm.go` `cacheControlFromMetadata` |
| Chặn theo năng lực | agentcore `llm/litellm.go` `applyCallConfig` |
| Nhận diện endpoint chính thức + opt-in | litellm `provider/openai/capabilities.go` / `provider.go Config` |
| Danh tính cache (mỗi sách một gốc) | ainovel `internal/agents/build.go` `promptCacheBase` |
| Phát hiện đứt gãy | ainovel `internal/host/usage.go` `noteCacheBreak` |
| Định vị kiến trúc | ainovel `docs/architecture.md` §6.6 |
