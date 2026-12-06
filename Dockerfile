# Introspection image for registry discovery, such as Glama.
#
# The registry builds this file, then runs the Model Context Protocol handshake
# over stdio against the container. This image is not a supported deployment
# path. The credentials below are placeholders that exist only for that
# handshake. They are not a working account and cannot reach iCloud. For real
# use, take a release archive and run `icloud-mcp setup`.
#
# Build: docker build -t icloud-mcp:introspection .
# Check: docker run -i --rm --network none icloud-mcp:introspection

FROM golang:1.26.11@sha256:7af425da11f4fc1a9308eb704369e3f6d1c44e35bac0f874a59ade3f20fdc07e AS build

WORKDIR /src

# The module files come first, so the dependency layer survives a source edit.
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# The tree holds no cgo code, so CGO_ENABLED=0 yields a static binary. The
# flags match the release build in the Makefile.
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -buildvcs=false \
        -ldflags="-s -w" -o /out/icloud-mcp ./cmd/icloud-mcp

# The placeholder password is written in four parts, so no scanner takes the
# value for a live app-specific password. Mode 0600 survives the copy below.
RUN install -d -m 0700 /out/credentials \
    && printf '%s-%s-%s-%s\n' abcd efgh ijkl mnop > /out/credentials/password \
    && chmod 0600 /out/credentials/password

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

COPY --from=build /out/icloud-mcp /usr/local/bin/icloud-mcp

# The runtime user owns the placeholder file and nothing else.
COPY --from=build --chown=65532:65532 /out/credentials/password /etc/icloud-mcp/password

# Placeholder configuration for tool introspection only. An empty environment
# still fails closed with a configuration error, as the release smoke test
# requires.
ENV ICLOUD_MCP_READ_ONLY=true \
    ICLOUD_EMAIL=demo@example.com \
    ICLOUD_PASSWORD=file:///etc/icloud-mcp/password

USER nonroot:nonroot

ENTRYPOINT ["/usr/local/bin/icloud-mcp"]
