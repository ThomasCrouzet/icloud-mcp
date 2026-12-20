package icloud

import (
	"net/http"
	"strings"
	"testing"
)

// FuzzDecodeReportMultiStatus feeds server bytes to the REPORT decoder. A
// success must stay inside the response, propstat, and text limits. A failure
// must be a typed protocol or payload error, never a nil result without one.
func FuzzDecodeReportMultiStatus(f *testing.F) {
	f.Add([]byte(reportResponseXMLWithETag("event.ics", icsSimpleEvent, `"v1"`)))
	f.Add([]byte(reportResponseXMLWithETag("event%2Fpart.ics", icsSimpleEvent, `"report\tag\"`)))
	f.Add([]byte(principalResponseXML(testPrincipalPath)))
	f.Add([]byte(homeSetResponseXML("https://caldav.icloud.com/home/")))
	f.Add([]byte(emptyMultistatusXML()))
	f.Add([]byte(`<D:multistatus xmlns:D="DAV:"><D:response/><D:response/></D:multistatus>`))
	f.Add([]byte(`<D:multistatus xmlns:D="DAV:"><x><x><x></D:multistatus>`))
	f.Add([]byte(`<!DOCTYPE x [<!ENTITY y "expanded">]><D:multistatus xmlns:D="DAV:">&y;</D:multistatus>`))
	f.Add([]byte(`<D:multistatus xmlns:D="DAV:" xmlns:X="urn:test">` + strings.Repeat(`<X:n>`, maxReportXMLDepth) + strings.Repeat(`</X:n>`, maxReportXMLDepth) + `</D:multistatus>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		responses, err := decodeReportMultiStatus(data, http.StatusMultiStatus)
		if err != nil {
			typed := AsICloudError(err)
			if typed == nil || (typed.Code != CodeProtocolError && typed.Code != CodePayloadTooLarge) {
				t.Fatalf("error = %v, want a protocol or payload error", err)
			}
			if responses != nil {
				t.Fatalf("error %v returned %d responses", err, len(responses))
			}
			return
		}
		if validateErr := validateReportMultiStatus(data, http.StatusMultiStatus); validateErr != nil {
			t.Fatalf("decode accepted a body that validation refuses: %v", validateErr)
		}
		if len(responses) > maxReportResponses {
			t.Fatalf("decoded %d responses above the cap %d", len(responses), maxReportResponses)
		}
		propstats := 0
		text := 0
		for _, response := range responses {
			propstats += len(response.Propstats)
			text += len(response.Href) + len(response.Status)
			for _, propstat := range response.Propstats {
				text += len(propstat.Status) + len(propstat.Prop.CalendarData) + len(propstat.Prop.DisplayName)
				for _, etag := range propstat.Prop.GetETags {
					text += len(etag)
				}
			}
		}
		if propstats > maxReportPropstats {
			t.Fatalf("decoded %d propstats above the cap %d", propstats, maxReportPropstats)
		}
		if text > len(data) {
			t.Fatalf("decoded %d text bytes from a %d byte body", text, len(data))
		}
	})
}
