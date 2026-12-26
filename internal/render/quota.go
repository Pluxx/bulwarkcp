package render

const QuotaUnit = "bulwarkcp-quota.service"

// QuotaUnitFile switches the limits of the file system on at each boot.
func QuotaUnitFile() (File, error) {
	files, err := renderAll([]item{{true, "quota-service.tmpl", File{Path: UnitDir + QuotaUnit}}}, nil)
	if err != nil {
		return File{}, err
	}
	return files[0], nil
}
