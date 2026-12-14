package chat

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const jobsPerPage = 6

func jobCreatedBefore(a, b *Job) bool {
	return a.Created.Before(b.Created) || (a.Created.Equal(b.Created) && a.ID < b.ID)
}

// Default queries follow the selected checkpoint. Explicit IDs still allow an
// owner to retrieve a prior session's result without switching back to it.
func (s *Service) currentJobsLocked(own string) []*Job {
	session := s.sessionIDLocked(own)
	var jobs []*Job
	for _, j := range s.jobs {
		if j.Owner == own && (j.SessionID == session || j.SessionID == "" && s.sessions[own] == 0) {
			jobs = append(jobs, j)
		}
	}
	// Running first, then the owner's queue in dispatch order, then recent history.
	sort.Slice(jobs, func(a, b int) bool {
		x, y := jobs[a], jobs[b]
		if jobLive(x) != jobLive(y) {
			return jobLive(x)
		}
		if !jobLive(x) {
			return jobCreatedBefore(y, x)
		}
		if (x.Status == "queued") != (y.Status == "queued") {
			return y.Status == "queued"
		}
		return jobCreatedBefore(x, y)
	})
	return jobs
}

func jobList(jobs []*Job, arg string) string {
	page := 1
	if arg != "" {
		var err error
		if page, err = strconv.Atoi(arg); err != nil || page < 1 {
			return "用法：/jobs [页码]"
		}
	}
	if len(jobs) == 0 {
		return "当前会话还没有任务。"
	}
	pages := (len(jobs) + jobsPerPage - 1) / jobsPerPage
	if page > pages {
		return fmt.Sprintf("页码超出范围，共 %d 页", pages)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "当前会话 · %d 个任务 · %d/%d", len(jobs), page, pages)
	start := (page - 1) * jobsPerPage
	for _, j := range jobs[start:min(start+jobsPerPage, len(jobs))] {
		// Keep the index safe to display in groups. Never echo prompts or results.
		fmt.Fprintf(&b, "\n%s · %s · %s", j.ID, statusLabel(j.Status), formatSessionTime(j.Created))
	}
	b.WriteString("\n/status ID 查看进度，/cancel ID 只停一项，/result ID 查看结果。")
	if page < pages {
		fmt.Fprintf(&b, "\n下一页发 /jobs %d", page+1)
	}
	return b.String()
}

func (s *Service) jobCommandLocked(own, cmd, arg string, now time.Time, pending ConfirmRequest) string {
	switch cmd {
	case "jobs", "任务列表":
		return jobList(s.currentJobsLocked(own), arg)
	case "stop", "停止":
		if arg == "" {
			return s.stopOwnerLocked(own, now)
		}
		cmd = "cancel"
	}
	result := cmd == "result" || cmd == "结果"
	cancel := cmd == "cancel" || cmd == "取消"
	if cancel && arg == "" {
		return "用法：/ds cancel 任务ID。发 /jobs 查看任务，/stop 停止当前对话的所有任务。"
	}
	page := 1
	if result {
		fields := strings.Fields(arg)
		if len(fields) > 0 {
			arg = fields[0]
		}
		if len(fields) > 1 {
			var err error
			page, err = strconv.Atoi(fields[1])
			if err != nil || page < 1 || len(fields) > 2 {
				return "用法：/ds result 任务ID [页码]"
			}
		}
	}
	var j *Job
	if arg != "" {
		j = s.jobs[arg]
	} else {
		jobs := s.currentJobsLocked(own)
		if len(jobs) > 0 {
			j = jobs[0]
			if result {
				// /result keeps the latest-submission convention, unlike /status.
				for _, candidate := range jobs[1:] {
					if jobCreatedBefore(j, candidate) {
						j = candidate
					}
				}
			}
		}
	}
	if j == nil || j.Owner != own {
		return "未找到当前会话中属于你的任务。"
	}
	if cancel && jobLive(j) {
		if j.Status == "queued" {
			if err := s.cancelPendingLocked(j.ID, false); err != nil {
				if err == errSteeringConsumed {
					return "补充已被当前任务读取；如需停止该任务，请发 /cancel " + s.pending[j.ID].steerTarget
				}
				return "撤回补充失败，原任务仍可能读取。请重试 /cancel " + j.ID
			}
			j.Status = "cancelled"
		} else if stop := s.cancel[j.ID]; stop != nil && j.Status == "running" {
			stop()
			j.Status = "cancelling"
		}
		j.Updated = now
		if err := s.saveLocked(); err != nil {
			return "已请求停止任务，但保存状态失败，请检查存储目录写入权限。"
		}
	}
	if result && !jobLive(j) {
		pages := textPages(j.Result, 1200)
		if page > len(pages) {
			return fmt.Sprintf("页码超出范围，共 %d 页", len(pages))
		}
		return formatResultPage(j.Status, j.ID, pages[page-1], page, len(pages))
	}
	response := "任务 " + j.ID + "：" + statusLabel(j.Status)
	switch j.Status {
	case "running":
		if !j.Updated.IsZero() {
			response += " · 已运行 " + max(0, now.Sub(j.Updated)).Truncate(time.Second).String()
		}
		switch {
		case pending.Seq != 0 && pending.Kind == "input":
			response += "\n等待你补充信息，请直接回复原问题。"
		case pending.Seq != 0:
			response += "\n等待你确认操作，请查看确认消息。"
		case j.Progress != "":
			response += "\n" + j.Progress
		}
	case "queued":
		pos := 1
		for _, other := range s.jobs {
			if other.Owner == own && other.SessionID == j.SessionID && other.Status == "queued" && jobCreatedBefore(other, j) {
				pos++
			}
		}
		response += fmt.Sprintf(" · 本会话第 %d 位", pos)
	}
	if j.Status == "running" || j.Status == "queued" {
		response += "\n只停这项发 /cancel " + j.ID + "，查看全部发 /jobs。"
	}
	return response
}
