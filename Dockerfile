FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/kioku ./cmd/kioku

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kioku /kioku
# Fail closed: production checks apply unless the environment says otherwise.
ENV KIOKU_ENV=production
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/kioku", "serve"]
