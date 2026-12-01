package tui

import (
	"context"

	"ai-edr/internal/config"
	"ai-edr/internal/operatorcli"

	tea "github.com/charmbracelet/bubbletea"
)

type modelCatalogResult struct {
	report   operatorcli.CatalogReport
	observed config.Config
	err      error
}

func (m *AgentModel) requestModelCatalog() tea.Cmd {
	if len(m.draftImages) > 0 {
		m.appendLine("info", "请先移除图片再提交 /model list。", "model catalog")
		m.refreshViewport()
		return nil
	}
	m.clearInputDraft()
	m.resetInputUndo()
	m.historyIdx = -1
	m.returnToLiveTail()
	defer func() {
		m.recalcLayout()
		m.refreshViewport()
		m.scheduleInputCursorAnchor()
	}()
	if m.modelCatalogBusy {
		m.appendLine("info", "正在读取主模型账号的实时目录。", "model catalog")
		return nil
	}
	m.modelCatalogBusy = true
	m.appendLine("info", "正在读取主模型账号的实时目录。", "model catalog")
	ctx, cfg := m.balanceCtx, m.operatorConfig()
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		report, observed, err := operatorcli.PrimaryCatalog(ctx, cfg)
		return modelCatalogResult{report: report, observed: observed, err: err}
	}
}

func (m *AgentModel) finishModelCatalog(result modelCatalogResult) {
	m.modelCatalogBusy = false
	if m.quitting {
		return
	}
	if result.err != nil {
		m.appendLine("error", result.err.Error(), "model catalog")
	} else {
		if cfg, ok := m.operatorConfig().WithPrimaryCatalogObservation(result.observed); ok {
			m.operatorCatalog = &result.observed
			title := cfg.ModelDisplayInfo()
			if title != config.GlobalConfig.ModelDisplayInfo() {
				title += " · 问答/媒体"
			}
			m.title, m.startupInfo.ModelInfo = title, title
			m.bannerCache, m.bannerCacheW = "", 0
			m.recalcLayout()
		}
		m.appendResultLine(result.report.Summary, result.report.Details)
	}
	m.refreshViewport()
	m.scheduleInputCursorAnchor()
}
