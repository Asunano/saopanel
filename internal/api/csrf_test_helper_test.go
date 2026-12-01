package api

import "net/http"

const testCSRFToken = "test-csrf-token"

func addTestCSRF(req *http.Request) {
	req.AddCookie(&http.Cookie{Name: CSRFCookie, Value: testCSRFToken})
	req.Header.Set(csrfHeader, testCSRFToken)
}
