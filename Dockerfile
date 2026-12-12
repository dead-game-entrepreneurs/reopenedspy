FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/... \
    && cp /usr/local/go/LICENSE /out/Go-LICENSE.txt

FROM scratch
COPY --from=build /out/reopenedspy /
COPY --from=build /out/reopenedspy-import-openspy /
COPY --from=build /out/reopenedspy-news /
COPY --from=build /out/Go-LICENSE.txt /licenses/Go-LICENSE.txt
COPY LICENSE THIRD_PARTY_NOTICES.md /licenses/
USER 10001:10001
EXPOSE 6667/tcp 27900/udp 27901/udp 28900/tcp 28902/tcp 28910/tcp 29900/tcp 29901/tcp 29910/udp 29920/tcp
ENTRYPOINT ["/reopenedspy"]
