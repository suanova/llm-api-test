package report

import (
	"fmt"
	"sort"
	"strings"
)

func mdCell(s string) string {
	s = sanitizeString(s)
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func truncateText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func renderReport(sc Scorecard, diffs []DiffRow, manifestFiles int) string {
	var b strings.Builder
	title := "供应商准入验收报告（草稿）"
	if sc.Supplier != "" {
		title = mdCell(sc.Supplier) + " — 供应商准入验收报告（草稿）"
	}
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "> 由 `llm-api-test report` 生成于 %s。未提供的声明（E-1）、承诺（E-2）、冻结计划（E-3）与计费数据需人工补充；自动结论仅为初判，不构成最终准入判定。\n\n", sc.GeneratedAt)

	b.WriteString("## 1. 测试对象与冻结配置\n\n")
	fmt.Fprintf(&b, "- 供应商：%s\n", mdCell(nonEmpty(sc.Supplier, "待补充")))
	fmt.Fprintf(&b, "- 渠道：%s\n", mdCell(nonEmpty(sc.Channel, "待补充")))
	fmt.Fprintf(&b, "- 模型：%s\n", mdCell(strings.Join(sc.Models, ", ")))
	fmt.Fprintf(&b, "- 覆盖入口（输入报告）：%s\n", mdCell(strings.Join(sc.APIFormats, ", ")))
	urls := map[string]bool{}
	profiles := []string{}
	for _, c := range sc.Compatibility {
		if c.BaseURL != "" {
			urls[c.BaseURL] = true
		}
		if c.Profile != nil {
			profiles = append(profiles, fmt.Sprintf("%s（source=%s, generated=%s, reviewed=%s）", mdCell(c.Profile.Model), mdCell(c.Profile.Source), mdCell(c.Profile.Generated), mdCell(c.Profile.Reviewed)))
		}
	}
	for _, s := range sc.Sanity {
		if s.BaseURL != "" {
			urls[s.BaseURL] = true
		}
	}
	urlList := make([]string, 0, len(urls))
	for u := range urls {
		urlList = append(urlList, u)
	}
	sort.Strings(urlList)
	fmt.Fprintf(&b, "- 端点：%s\n", mdCell(strings.Join(urlList, ", ")))
	if len(profiles) > 0 {
		fmt.Fprintf(&b, "- 基线 profile：%s\n", strings.Join(profiles, "; "))
	} else {
		b.WriteString("- 基线 profile：未提供\n")
	}
	if len(sc.Baselines) == 0 {
		b.WriteString("- 基线报告：NO_BASELINE\n")
	} else {
		names := make([]string, 0, len(sc.Baselines))
		for _, bl := range sc.Baselines {
			names = append(names, fmt.Sprintf("%s (%s)", bl.Name, bl.Layer))
		}
		fmt.Fprintf(&b, "- 基线报告：%s\n", mdCell(strings.Join(names, "; ")))
	}
	b.WriteString("- 输入报告：\n")
	for _, in := range sc.Inputs {
		fmt.Fprintf(&b, "  - %s → `evidence/%s`（%d 个对象：%s）\n", mdCell(in.Name), in.Layer, in.Reports, mdCell(strings.Join(in.Kinds, ", ")))
	}
	b.WriteString("\n")

	b.WriteString("## 2. 时间窗\n\n")
	fmt.Fprintf(&b, "- 报告生成时间（不等同于测试时间）：%s\n", sc.GeneratedAt)
	first, last := "", ""
	for _, bm := range sc.Benchmarks {
		if bm.StartedAt != "" && (first == "" || bm.StartedAt < first) {
			first = bm.StartedAt
		}
		if bm.FinishedAt != "" && (last == "" || bm.FinishedAt > last) {
			last = bm.FinishedAt
		}
	}
	if first != "" || last != "" {
		fmt.Fprintf(&b, "- 测试时间窗（benchmark 输入）：%s ~ %s\n", nonEmpty(first, "未记录"), nonEmpty(last, "未记录"))
	} else {
		b.WriteString("- 测试时间窗：未记录（输入报告未包含统一时间戳，需人工补充）\n")
	}
	b.WriteString("\n")

	b.WriteString("## 3. 一致性与功能结果\n\n")
	b.WriteString("### 3.1 Compatibility\n\n")
	if len(sc.Compatibility) == 0 {
		b.WriteString("未提供 compatibility 报告。\n\n")
	} else {
		b.WriteString("| 模型 | 协议 | 通过/总数 | 默认通过/总数 | 探针通过/总数 | FAIL | INCONCLUSIVE | NOT_RUN | Support |\n|---|---|---|---|---|---|---|---|---|\n")
		for _, c := range sc.Compatibility {
			fmt.Fprintf(&b, "| %s | %s | %d/%d | %d/%d | %d/%d | %d | %d | %d | %v |\n",
				mdCell(c.Model), mdCell(c.APIFormat), c.Passed, c.Total, c.DefaultPassed, c.DefaultTotal,
				c.ProbePassed, c.ProbeTotal, c.Failed, c.Inconclusive, c.NotRun, c.Support)
		}
		b.WriteString("\n")
	}
	b.WriteString("### 3.2 质量 sanity\n\n")
	if len(sc.Sanity) == 0 {
		b.WriteString("未提供 sanity 报告（`NOT_RUN`，需补测或注明原因）。\n\n")
	} else {
		b.WriteString("| 模型 | 协议 | Suite | 通过/总数 | Support | 域结果 |\n|---|---|---|---|---|---|\n")
		for _, s := range sc.Sanity {
			domains := make([]string, 0, len(s.Domains))
			for _, d := range s.Domains {
				domains = append(domains, fmt.Sprintf("%s %d/%d", d.Domain, d.Passed, d.Total))
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %d/%d | %v | %s |\n",
				mdCell(s.Model), mdCell(s.APIFormat), mdCell(s.Suite), s.Passed, s.Total, s.Support, mdCell(strings.Join(domains, "; ")))
		}
		b.WriteString("\n")
	}

	b.WriteString("### 3.3 非通过用例\n\n")
	var findings []struct {
		model, format string
		f             CaseFinding
	}
	for _, c := range sc.Compatibility {
		for _, f := range c.NonPass {
			findings = append(findings, struct {
				model, format string
				f             CaseFinding
			}{c.Model, c.APIFormat, f})
		}
	}
	for _, s := range sc.Sanity {
		for _, f := range s.NonPass {
			findings = append(findings, struct {
				model, format string
				f             CaseFinding
			}{s.Model, s.APIFormat, f})
		}
	}
	if len(findings) == 0 {
		b.WriteString("无。\n\n")
	} else {
		b.WriteString("| 用例 ID | 模型 | 协议 | 判定 | 详情 | 证据 |\n|---|---|---|---|---|---|\n")
		for _, x := range findings {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
				mdCell(x.f.ID), mdCell(x.model), mdCell(x.format), mdCell(x.f.Verdict),
				mdCell(truncateText(x.f.Detail, 180)), mdCell(x.f.EvidencePath))
		}
		b.WriteString("\n")
	}

	b.WriteString("## 4. 性能、门槛与稳定性\n\n")
	b.WriteString("### 4.1 TTFT gate\n\n")
	if len(sc.Gate) == 0 {
		b.WriteString("未提供 gate 报告（如已声明文本入口 TTFT 承诺，需补测）。\n\n")
	} else {
		b.WriteString("| 模型 | 协议 | 档位 | 适用 | 状态 | 原因 | TTFT p50/p90/p99 (ms) | 缓存状态 |\n|---|---|---|---|---|---|---|---|\n")
		for _, g := range sc.Gate {
			stats := "n/a"
			if g.TTFT != nil {
				stats = fmt.Sprintf("%d/%d/%d", g.TTFT.P50, g.TTFT.P90, g.TTFT.P99)
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %v | %s | %s | %s | %s |\n",
				mdCell(g.Model), mdCell(g.APIFormat), mdCell(g.Tier), g.Applicable, mdCell(g.Status),
				mdCell(truncateText(strings.Join(g.Reasons, "; "), 160)), stats, mdCell(g.CacheStatus))
		}
		b.WriteString("\n")
	}
	b.WriteString("### 4.2 Cache\n\n")
	if len(sc.Cache) == 0 {
		b.WriteString("未提供 cache 报告。\n\n")
	} else {
		b.WriteString("| 模型 | 协议 | 设计 | Verdict | Failed |\n|---|---|---|---|---|\n")
		for _, c := range sc.Cache {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %d |\n",
				mdCell(c.Model), mdCell(c.APIFormat), mdCell(c.Design), mdCell(c.Verdict), c.Failed)
		}
		b.WriteString("\n")
	}
	b.WriteString("### 4.3 Benchmark / Soak\n\n")
	if len(sc.Benchmarks) == 0 && len(sc.Soak) == 0 {
		b.WriteString("未提供 benchmark/soak 报告。\n\n")
	} else {
		if len(sc.Benchmarks) > 0 {
			b.WriteString("| 模型 | 协议 | 模式 | 场景 | 请求数 | 失败 | 断言 | ElapsedMS |\n|---|---|---|---|---|---|---|---|\n")
			for _, bm := range sc.Benchmarks {
				assert := "n/a"
				if bm.Assertion != nil {
					assert = fmt.Sprintf("%d/%d", bm.Assertion.Passed, bm.Assertion.Checked)
				}
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %d | %s | %d |\n",
					mdCell(bm.Model), mdCell(bm.APIFormat), mdCell(bm.Mode), mdCell(nonEmpty(bm.Scenario, bm.Prompt)),
					bm.TotalRequests, bm.Failed, assert, bm.ElapsedMS)
			}
			b.WriteString("\n")
		}
		if len(sc.Soak) > 0 {
			b.WriteString("| 模型 | 协议 | Case | 成功/轮次 | 失败 | 中止 | 可用率 |\n|---|---|---|---|---|---|---|\n")
			for _, sk := range sc.Soak {
				fmt.Fprintf(&b, "| %s | %s | %s | %d/%d | %d | %v | %.2f%% |\n",
					mdCell(sk.Model), mdCell(sk.APIFormat), mdCell(sk.CaseID), sk.Ok, sk.Turns, sk.Failed, sk.Aborted, sk.OKRate*100)
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("### 4.4 参数语义观察（非门槛）\n\n")
	if len(sc.Semantics) == 0 {
		b.WriteString("未提供 semantics 报告。\n\n")
	} else {
		b.WriteString("| 模型 | 协议 | 观察事实 | 失败请求 |\n|---|---|---|---|\n")
		for _, sem := range sc.Semantics {
			keys := make([]string, 0, len(sem.Facts))
			for k := range sem.Facts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, k+"="+sem.Facts[k])
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %d |\n", mdCell(sem.Model), mdCell(sem.APIFormat),
				mdCell(truncateText(strings.Join(parts, "; "), 320)), sem.Failed)
		}
		b.WriteString("\n")
	}
	b.WriteString("## 5. 缺测 / 不可比标记\n\n")
	notRun, inconclusive := 0, 0
	for _, c := range sc.Compatibility {
		notRun += c.NotRun
		inconclusive += c.Inconclusive
	}
	fmt.Fprintf(&b, "- `NOT_RUN`（compatibility）：%d\n", notRun)
	fmt.Fprintf(&b, "- `INCONCLUSIVE`（compatibility）：%d\n", inconclusive)
	if len(sc.Baselines) == 0 {
		b.WriteString("- `NO_BASELINE`：未提供基线报告，E-4 表的基线列均为 `NO_BASELINE`\n")
	}
	b.WriteString("- 未在本工具输入中的交付域：计费核验（e2e quota/退费，需 #2 数据）、多模态/异步任务（#1）、供应商声明 E-1/E-2 与冻结计划 E-3 —— 均按需人工补充，不得写成通过。\n\n")

	b.WriteString("## 6. 差异与整改\n\n")
	fmt.Fprintf(&b, "- 差异总数：%d（P1：%d / P2：%d），详见 `diffs.csv`（证据内副本 `evidence/diffs/diffs.csv`）。\n", sc.Totals.DiffRows, sc.Totals.DiffP1, sc.Totals.DiffP2)
	if len(diffs) > 0 {
		b.WriteString("\n| 用例 ID | 协议 | 优先级 | 状态 | 差异摘要 |\n|---|---|---|---|---|\n")
		for _, d := range diffs {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
				mdCell(d.CaseID), mdCell(d.Protocol), mdCell(d.Priority), mdCell(d.Status), mdCell(truncateText(d.Difference, 120)))
		}
	}
	b.WriteString("\n\n## 7. 证据索引\n\n")
	fmt.Fprintf(&b, "- `scorecard.json`（本报告的机器可读汇总）\n")
	fmt.Fprintf(&b, "- `diffs.csv`（E-4 整改表）\n")
	fmt.Fprintf(&b, "- `evidence/manifest.json`（SHA256 清单，共 %d 个证据文件）\n", manifestFiles)
	b.WriteString("- `evidence.zip`（脱敏交付包：本报告、判定记录、差异表、scorecard 与 evidence/；完整性校验 `evidence.zip.sha256`）\n")
	b.WriteString("- `evidence/layers/`：脱敏后的输入报告与 scorecard\n")
	b.WriteString("- `evidence/requests/`：逐用例脱敏请求/响应/SSE 证据\n")
	b.WriteString("- `evidence/diffs/diffs.csv`：E-4 副本\n")
	b.WriteString("- 指标口径版本：llm-api-test report v1；分位数口径以各输入报告为准（nearest-rank）\n")
	return b.String()
}

type entryKey struct{ model, format string }

func entryPreliminary(compat *CompatScore, sanity *SanityScore, diffs []DiffRow) (status string, note string) {
	p1Fail, p1Pending, p2Open, baselineShared := 0, 0, 0, 0
	for _, d := range diffs {
		if d.Status == "基线共有" {
			baselineShared++
			continue
		}
		if d.Priority == "P1" {
			if d.Status == "待整改" {
				p1Fail++
			} else {
				p1Pending++
			}
		} else {
			p2Open++
		}
	}
	notes := []string{}
	if baselineShared > 0 {
		notes = append(notes, fmt.Sprintf("基线共有 %d 项", baselineShared))
	}
	if compat == nil {
		return "待补测（缺少 compatibility 报告）", strings.Join(notes, "; ")
	}
	switch {
	case p1Fail > 0:
		status = "不通过（存在 P1 差异，需整改复测）"
	case p1Pending > 0:
		status = "待补测/复测（存在未闭合 P1 项）"
	case p2Open > 0:
		status = "有条件通过（待闭合 P2 差异）"
	default:
		status = "待人工确认（声明/承诺/计费未在自动输入中）"
	}
	if sanity == nil {
		notes = append(notes, "sanity 未提供")
	} else if sanity.Passed != sanity.Total {
		notes = append(notes, fmt.Sprintf("sanity %d/%d", sanity.Passed, sanity.Total))
	}
	return status, strings.Join(notes, "; ")
}

func renderDecisionRecord(sc Scorecard, diffs []DiffRow) string {
	var b strings.Builder
	b.WriteString("# 准入判定记录（草稿）\n\n")
	b.WriteString("> 自动生成初稿；最终判定、例外/豁免与签署需按标准第 7 节由业务负责人和技术对接确认。\n\n")
	b.WriteString("## 判定信息\n\n")
	b.WriteString("| 字段 | 值 |\n|---|---|\n")
	fmt.Fprintf(&b, "| 记录 ID / 日期 | AUTO-%s / %s |\n", mdCell(sc.GeneratedAt), mdCell(sc.GeneratedAt))
	fmt.Fprintf(&b, "| 供应商 / 渠道 / 模型 | %s / %s / %s |\n", mdCell(nonEmpty(sc.Supplier, "待补充")), mdCell(nonEmpty(sc.Channel, "待补充")), mdCell(strings.Join(sc.Models, ", ")))
	fmt.Fprintf(&b, "| 声明入口（输入覆盖） | %s |\n", mdCell(strings.Join(sc.APIFormats, ", ")))
	fmt.Fprintf(&b, "| 基线 | %s |\n", mdCell(baselineLabel(sc)))
	b.WriteString("| 版本/冻结 | 待补充（E-1/E-2/E-3） |\n\n")

	entries := map[entryKey]bool{}
	for _, c := range sc.Compatibility {
		entries[entryKey{c.Model, c.APIFormat}] = true
	}
	for _, s := range sc.Sanity {
		entries[entryKey{s.Model, s.APIFormat}] = true
	}
	for _, g := range sc.Gate {
		entries[entryKey{g.Model, g.APIFormat}] = true
	}
	for _, c := range sc.Cache {
		entries[entryKey{c.Model, c.APIFormat}] = true
	}
	for _, s := range sc.Soak {
		entries[entryKey{s.Model, s.APIFormat}] = true
	}
	for _, bm := range sc.Benchmarks {
		entries[entryKey{bm.Model, bm.APIFormat}] = true
	}
	keys := make([]entryKey, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].model != keys[j].model {
			return keys[i].model < keys[j].model
		}
		return keys[i].format < keys[j].format
	})

	compatBy := map[entryKey]*CompatScore{}
	for i := range sc.Compatibility {
		c := &sc.Compatibility[i]
		compatBy[entryKey{c.Model, c.APIFormat}] = c
	}
	sanityBy := map[entryKey]*SanityScore{}
	for i := range sc.Sanity {
		s := &sc.Sanity[i]
		sanityBy[entryKey{s.Model, s.APIFormat}] = s
	}
	gateBy := map[entryKey][]GateScore{}
	for _, g := range sc.Gate {
		gateBy[entryKey{g.Model, g.APIFormat}] = append(gateBy[entryKey{g.Model, g.APIFormat}], g)
	}
	cacheBy := map[entryKey][]CacheScore{}
	for _, c := range sc.Cache {
		cacheBy[entryKey{c.Model, c.APIFormat}] = append(cacheBy[entryKey{c.Model, c.APIFormat}], c)
	}

	b.WriteString("## 逐入口判定表（自动初判）\n\n")
	b.WriteString("| 模型 | 入口 | 兼容性 | Sanity | Gate / Cache | P1 | P2 | 初步结论 | 备注 |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, k := range keys {
		compat := compatBy[k]
		sanity := sanityBy[k]
		gate := gateBy[k]
		cache := cacheBy[k]
		var fdiffs []DiffRow
		for _, d := range diffs {
			if d.Model == k.model && d.Protocol == k.format {
				fdiffs = append(fdiffs, d)
			}
		}
		p1Open, p2Open := 0, 0
		for _, d := range fdiffs {
			if d.Status == "基线共有" {
				continue
			}
			if d.Priority == "P1" {
				p1Open++
			} else {
				p2Open++
			}
		}
		compatText, sanityText := "未提供", "未提供"
		if compat != nil {
			compatText = fmt.Sprintf("%d/%d FAIL=%d INCONCLUSIVE=%d NOT_RUN=%d support=%v", compat.Passed, compat.Total, compat.Failed, compat.Inconclusive, compat.NotRun, compat.Support)
		}
		if sanity != nil {
			sanityText = fmt.Sprintf("%d/%d", sanity.Passed, sanity.Total)
		}
		gateCache := make([]string, 0, len(gate)+len(cache))
		gateCache = append(gateCache, gateParts(gate)...)
		gateCache = append(gateCache, cacheParts(cache)...)
		gateCacheText := "未提供"
		if len(gateCache) > 0 {
			gateCacheText = strings.Join(gateCache, "; ")
		}
		status, note := entryPreliminary(compat, sanity, fdiffs)
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %d | %d | %s | %s |\n",
			mdCell(k.model), mdCell(k.format), mdCell(compatText), mdCell(sanityText),
			mdCell(gateCacheText), p1Open, p2Open, mdCell(status), mdCell(note))
	}
	b.WriteString("\n## 模型/渠道级汇总\n\n")
	b.WriteString("- 自动初判汇总：待人工确认（按入口限定范围见上表；需结合 E-1/E-2 声明、承诺值与计费核验结果）。\n")
	b.WriteString("- 可准入范围：待人工确认。\n\n")
	b.WriteString("## 整改与复测\n\n")
	fmt.Fprintf(&b, "- 差异项共 %d 条（P1 %d / P2 %d），明细见 `diffs.csv`。\n", sc.Totals.DiffRows, sc.Totals.DiffP1, sc.Totals.DiffP2)
	b.WriteString("- 整改验收条件与复测结果：待按 E-4 表逐项确认；复测使用新 work 目录，不覆盖旧证据。\n\n")
	b.WriteString("## 例外与豁免\n\n待人工填写（业务负责人批准并记录原因、范围、期限）。\n\n")
	b.WriteString("## 计费核验结论\n\n未提供（e2e quota、失败/退费、流式/非流式一致性需独立计费对账数据，见 #2）。\n\n")
	b.WriteString("## 最终决定与签署\n\n- 最终决定：待业务负责人 / 技术对接确认（通过 / 有条件通过 / 不通过）\n- 签署日期：待补充\n")
	return b.String()
}

func gateParts(gate []GateScore) []string {
	parts := make([]string, 0, len(gate))
	for _, g := range gate {
		parts = append(parts, g.Tier+":"+g.Status)
	}
	return parts
}

func cacheParts(cache []CacheScore) []string {
	parts := make([]string, 0, len(cache))
	for _, c := range cache {
		parts = append(parts, c.Design+":"+c.Verdict)
	}
	return parts
}

func baselineLabel(sc Scorecard) string {
	if len(sc.Baselines) == 0 {
		return "NO_BASELINE"
	}
	names := make([]string, 0, len(sc.Baselines))
	for _, b := range sc.Baselines {
		names = append(names, b.Name)
	}
	return strings.Join(names, ", ")
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
