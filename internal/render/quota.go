package render

const QuotaUnit = "bulwarkcp-quota.service"

// QuotaUnitFile switches the limits of the file system on at each boot.
func QuotaUnitFile() (File, error) {
	content, err := execute("quota-service.tmpl", nil)
	return File{Path: UnitDir + QuotaUnit, Content: content, Mode: 0o644}, err
}
