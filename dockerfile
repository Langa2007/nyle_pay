FROM golang:1.22-alpine AS build
WORKDIR /src

COPY nylepay-go/go.mod nylepay-go/go.sum ./
RUN go mod download
COPY nylepay-go/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/nylepay ./cmd/server

FROM alpine:3.21
RUN addgroup -S nylepay && adduser -S -G nylepay nylepay \
    && apk add --no-cache ca-certificates
COPY --from=build /out/nylepay /usr/local/bin/nylepay
USER nylepay
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/nylepay"]
