FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN go mod tidy && go test -v ./... && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /go-stream .

FROM alpine:3.21
RUN adduser -D -u 10001 app
COPY --from=build /go-stream /go-stream
USER app
EXPOSE 8080
ENTRYPOINT ["/go-stream"]
