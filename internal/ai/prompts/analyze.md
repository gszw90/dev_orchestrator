候选 Issue（编号、状态、标题）：
{{untrusted "issues" .Candidates}}

当前 Issue #{{.Issue.Number}}：
{{untrusted (printf "issue#%d" .Issue.Number) .IssueText}}
{{- if .Feedback}}

上一版分析：
{{untrusted "previous-analysis" .Previous}}

仓库所有者的修改意见：
{{untrusted "feedback" .Feedback}}
{{- end}}
