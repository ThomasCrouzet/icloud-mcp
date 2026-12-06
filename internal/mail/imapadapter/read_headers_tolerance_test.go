package imapadapter

import "testing"

// legacyCuratedHeaders lists header values that real senders still produce and
// that a strict parser rejects: an obsolete In-Reply-To phrase (RFC 5322
// section 4.5.4), an unbracketed JavaMail Message-ID, a Message-ID without a
// domain, an unterminated References entry, and a Reply-To without an address.
var legacyCuratedHeaders = map[string]string{
	"obs-in-reply-to":          "Message-ID: <wire@example.test>\r\nIn-Reply-To: Your message of Mon\r\n",
	"unbracketed-message-id":   "Message-ID: 1234.JavaMail.root@host\r\n",
	"message-id-without-at":    "Message-ID: <abc>\r\n",
	"unterminated-reference":   "Message-ID: <wire@example.test>\r\nReferences: <a@b> <c@d\r\n",
	"reply-to-without-address": "Message-ID: <wire@example.test>\r\nReply-To: Foo Bar\r\n",
}

// TestFullMessageReadToleratesLegacyHeaders keeps the message and its
// attachment tree readable when one curated header is malformed. The reply
// projection keeps the strict parser, because a reply builds headers from it.
func TestFullMessageReadToleratesLegacyHeaders(t *testing.T) {
	for name, headers := range legacyCuratedHeaders {
		t.Run(name, func(t *testing.T) {
			fixture := newPageFixture(t, pageOptions{headers: []byte(headers + "\r\n")})
			uid := fixture.uids()[0]
			messages, err := fixture.session.FetchMetadata([]uint32{uid}, ProjectionFullMessage)
			if err != nil {
				t.Fatalf("full message read refused a legacy header: %v", err)
			}
			if len(messages) != 1 || messages[0].UID != uid {
				t.Fatalf("full message read = %+v", messages)
			}
			if _, err := fixture.session.FetchMetadata([]uint32{uid}, ProjectionReplyHeaders); !isAdapterKind(err, ErrorProtocol) {
				t.Fatalf("reply projection accepted a legacy header: %v", err)
			}
		})
	}
}
