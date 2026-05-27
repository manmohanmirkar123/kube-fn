FROM golang:1.22-alpine AS builder
WORKDIR /workspace
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -a -o /gateway ./gateway/cmd

FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /gateway .
USER 65532:65532
ENTRYPOINT ["/gateway"]
