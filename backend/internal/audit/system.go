package audit

// auditSystemUser is the UserID of an audit row written by a background job.
func AuditSystemUser(job string) string {
	return "system:" + job
}
