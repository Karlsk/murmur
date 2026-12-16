package service

// toolsource.go：workflow 侧统一工具来源（platform/tool.Source 的 task 型 Workflow 实现，
// swarm-phase1 spec 05 Option 2）。结构与 internal/mcp/service/toolsource.go 同构：
// 工厂方法零 IO，真实查库在 Tools/Invoke 惰性发生并加锁单轮缓存；Invoke 始终返回
// tool.ToolResult（错误即 IsError=true 喂回 LLM 自纠，不中断对话）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/Karlsk/murmur/internal/platform/tool"
	workflowapi "github.com/Karlsk/murmur/internal/workflow/api"
)

const (
	// wfToolPrefix 虚拟工具命名固定前缀（与 MCP s{serverID}__{tool} 命名空间零冲突）。
	wfToolPrefix = "wf__"
	// maxWFToolErrRunes Invoke 错误文本截断上限（与 mcp toolsource 对齐）。
	maxWFToolErrRunes = 2000
)

// defaultEmptyInputSchema 未声明 input_schema 的 task 型 workflow 回退参数 Schema（spec 05 §3.1）。
var defaultEmptyInputSchema = json.RawMessage(`{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`)

// resolvedWorkflowTool ensure 解析后的单条工作流虚拟工具定义与路由元数据。
type resolvedWorkflowTool struct {
	def        tool.ToolDef
	workflowID uint64
	hasSchema  bool
	fields     []workflowapi.SchemaField
}

// workflowToolSource 绑定工作流子集的 platform/tool.Source 实现：
// Tools 出清单（仅 status == published && type == task）、Invoke 按调用名路由到
// WorkflowService.Execute（TriggerSource="tool" + 嵌套深度 ctx 递增加 1 校验）。
type workflowToolSource struct {
	svc         *workflowService
	workflowIDs []uint64

	mu       sync.Mutex
	loaded   bool
	resolved []resolvedWorkflowTool
	byName   map[string]int
}

// 编译期断言：实现统一工具契约。
var _ tool.Source = (*workflowToolSource)(nil)

// ToolSourceFor 构造工作流虚拟工具来源（工厂方法，无 IO；workflowapi.WorkflowService 面）。
func (s *workflowService) ToolSourceFor(workflowIDs []uint64) tool.Source {
	return &workflowToolSource{
		svc:         s,
		workflowIDs: dedupUint64s(workflowIDs),
	}
}

// Tools 返回已发布 task 型工作流的工具定义清单（空切片 = 无可用工具）。
// 未发布、已停用或非 task 型工作流静默过滤；DB / schema 故障上抛由调用方降级处理。
func (b *workflowToolSource) Tools(ctx context.Context) ([]tool.ToolDef, error) {
	if err := b.ensure(ctx); err != nil {
		return nil, err
	}
	defs := make([]tool.ToolDef, len(b.resolved))
	for i := range b.resolved {
		defs[i] = b.resolved[i].def
	}
	return defs, nil
}

// Invoke 按调用名路由执行已发布的 task 型工作流。
// 始终返回 tool.ToolResult：深度超限 / 加载失败 / 未知名 / 入参不符 / 执行期状态变更或失败均走 IsError=true。
func (b *workflowToolSource) Invoke(ctx context.Context, call tool.ToolCall) tool.ToolResult {
	// 1. 递归深度前置把关（先于一切 IO：防 workflow -> react 节点 -> wf__self 无限递归）。
	nextDepth := nestDepthFrom(ctx) + 1
	if nextDepth > maxNestLevel {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("工作流嵌套深度超上限（限顶层 + %d 层）", maxNestLevel),
		}
	}

	// 2. 惰性加载并仅在已授权白名单内路由（严禁从未知名称直接解析 ID）。
	if err := b.ensure(ctx); err != nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: truncateWFErrRunes(fmt.Sprintf("加载工作流工具清单失败: %v", err), maxWFToolErrRunes),
		}
	}
	idx, ok := b.byName[call.Name]
	if !ok {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: fmt.Sprintf("未知工作流工具 %q：不在可用工具清单内", call.Name),
		}
	}
	target := b.resolved[idx]

	// 3. 入参解包与类型校验：
	//   - 空 input_schema：解包 args["input"] 纯字符串原文传入（严禁双重 JSON 包裹）；
	//   - 非空 input_schema：校验必填与类型并序列化为单层 JSON 对象文本传入。
	execInput, err := prepareWorkflowToolInput(call.Arguments, target.hasSchema, target.fields)
	if err != nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: truncateWFErrRunes(fmt.Sprintf("工作流工具 %s 参数校验失败: %v", call.Name, err), maxWFToolErrRunes),
		}
	}

	// 4. 实时执行（Execute 内重新 loadGraph 复查 status==published && type==task，拒绝 Trial 放行）。
	res, err := b.svc.Execute(withNestDepth(ctx, nextDepth), workflowapi.ExecuteWorkflowReq{
		ID:            target.workflowID,
		Input:         execInput,
		TriggerSource: "tool",
	})
	if err != nil {
		return tool.ToolResult{
			CallID:  call.ID,
			Name:    call.Name,
			IsError: true,
			Content: truncateWFErrRunes(err.Error(), maxWFToolErrRunes),
		}
	}
	return tool.ToolResult{
		CallID:  call.ID,
		Name:    call.Name,
		Content: res.Output,
	}
}

// ensure 惰性加载绑定工作流元数据：单次 ListByIDs 批量查，按入参序恢复，过滤非 published / 非 task。
// 首次成功后在单轮内缓存复用；失败不缓存（下次调用可重试）。
func (b *workflowToolSource) ensure(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return nil
	}
	if len(b.workflowIDs) == 0 {
		b.resolved = nil
		b.byName = map[string]int{}
		b.loaded = true
		return nil
	}
	wfs, err := b.svc.store.ListByIDs(ctx, b.workflowIDs)
	if err != nil {
		return fmt.Errorf("list bound workflows: %w", err)
	}
	byID := make(map[uint64]Workflow, len(wfs))
	for i := range wfs {
		byID[wfs[i].ID] = wfs[i]
	}

	resolved := make([]resolvedWorkflowTool, 0, len(wfs))
	byName := make(map[string]int, len(wfs))
	for _, id := range b.workflowIDs {
		wf, ok := byID[id]
		if !ok {
			continue
		}
		if wf.Status != string(workflowapi.StatusPublished) || wf.Type != string(workflowapi.WorkflowTypeTask) {
			continue
		}
		inputSchema, fields, hasSchema, err := buildWorkflowToolInputSchema(wf.InputSchema)
		if err != nil {
			return fmt.Errorf("build input schema for workflow %d: %w", wf.ID, err)
		}
		desc := wf.Description
		if desc == "" {
			desc = wf.Name
		}
		name := fmt.Sprintf("%s%d", wfToolPrefix, wf.ID)
		rt := resolvedWorkflowTool{
			def: tool.ToolDef{
				Name:        name,
				Description: desc,
				InputSchema: inputSchema,
			},
			workflowID: wf.ID,
			hasSchema:  hasSchema,
			fields:     fields,
		}
		byName[name] = len(resolved)
		resolved = append(resolved, rt)
	}
	b.resolved = resolved
	b.byName = byName
	b.loaded = true
	return nil
}

// buildWorkflowToolInputSchema 将 task 型 workflow.input_schema 映射为标准 JSON Schema：
//   - 未声明 / 空数组：回退 {"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}；
//   - 非空：将每个 SchemaField{name,type,required,description} 转为 properties + required。
func buildWorkflowToolInputSchema(schemaText *string) (json.RawMessage, []workflowapi.SchemaField, bool, error) {
	fields, err := schemaFields(schemaText)
	if err != nil {
		return nil, nil, false, err
	}
	if len(fields) == 0 {
		out := make(json.RawMessage, len(defaultEmptyInputSchema))
		copy(out, defaultEmptyInputSchema)
		return out, nil, false, nil
	}
	props := make(map[string]map[string]any, len(fields))
	var required []string
	for _, f := range fields {
		prop := map[string]any{
			"type": f.Type,
		}
		if f.Description != "" {
			prop["description"] = f.Description
		}
		props[f.Name] = prop
		if f.Required {
			required = append(required, f.Name)
		}
	}
	doc := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		doc["required"] = required
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, false, fmt.Errorf("marshal tool input schema: %w", err)
	}
	return json.RawMessage(raw), fields, true, nil
}

// prepareWorkflowToolInput 校验并提取传给 ExecuteWorkflowReq.Input 的文本：
//   - 空 input_schema：解包 args["input"] 字符串原文，拒绝缺失 / null / 非字符串；
//   - 非空 input_schema：校验顶层为 JSON 对象、required 字段在场非 null、声明字段类型匹配，
//     保持原 JSON 值类型（number/boolean 不转字符串）做单层序列化传入（optional 默认由 Execute 补齐）。
func prepareWorkflowToolInput(rawArgs json.RawMessage, hasSchema bool, fields []workflowapi.SchemaField) (string, error) {
	trimmed := bytes.TrimSpace(rawArgs)
	if !hasSchema {
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return "", fmt.Errorf("缺少必填字符串参数 input")
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
			return "", fmt.Errorf("参数必须为 JSON 对象")
		}
		rawVal, ok := obj["input"]
		if !ok {
			return "", fmt.Errorf("缺少必填参数 input")
		}
		if bytes.Equal(bytes.TrimSpace(rawVal), []byte("null")) {
			return "", fmt.Errorf("参数 input 必须为非空字符串")
		}
		var inputStr string
		if err := json.Unmarshal(rawVal, &inputStr); err != nil {
			return "", fmt.Errorf("参数 input 必须为字符串")
		}
		return inputStr, nil
	}

	obj := map[string]json.RawMessage{}
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
			return "", fmt.Errorf("参数必须为 JSON 对象")
		}
	}
	for _, f := range fields {
		rawVal, ok := obj[f.Name]
		if !ok {
			if f.Required {
				return "", fmt.Errorf("缺少必填字段 %s", f.Name)
			}
			continue
		}
		if !probeWorkflowArgType(rawVal, f.Type) {
			return "", fmt.Errorf("字段 %s 类型不符（期望 %s）", f.Name, f.Type)
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return "", fmt.Errorf("序列化参数失败: %w", err)
	}
	return string(b), nil
}

// probeWorkflowArgType 严格校验 JSON 字段值与 SchemaField.Type 匹配（禁止字符串冒充 number 或 null 冒充有效值）。
func probeWorkflowArgType(raw json.RawMessage, typ string) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return false
	}
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	default:
		return false
	}
}

// dedupUint64s 去重并保持原序，过滤 <=0 的非法 ID。
func dedupUint64s(ids []uint64) []uint64 {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// truncateWFErrRunes 按 rune 边界安全截断错误文本。
func truncateWFErrRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
