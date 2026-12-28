package app

import "net/http"

var publicLinkClient = newSubTemplateClient(false)

// linkClient downloads links the operator entered.
func (a *App) linkClient() *http.Client {
	if a.subTemplates != nil {
		return a.subTemplates.client
	}
	return publicLinkClient
}
