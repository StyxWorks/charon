package handlers

// previewSampleData fills in the sample event that a notification preview renders. Both preview endpoints use it,
// so the sample fields and their defaults stay the same.
func previewSampleData(data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	defaults := map[string]any{
		"Title":        "Preview Title",
		"Message":      "Preview Message",
		"HostName":     "preview-host",
		"HostIP":       "192.0.2.10",
		"ServiceCount": 1,
		"Services":     "preview-service",
	}
	for key, value := range defaults {
		if _, ok := data[key]; !ok {
			data[key] = value
		}
	}
	data["EventType"] = "preview"
	return data
}
