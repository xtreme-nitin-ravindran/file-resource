# file-resource — a read-only Concourse resource watching one URL-addressable
# file. Concourse runs /opt/resource/{check,in,out}; the binary dispatches on
# the basename it is invoked as, hence the symlinks.
#
# Build:  docker build -t xnitinx/file-resource .

# Build stage
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/file-resource .

# Runtime stage
FROM alpine:3.21
RUN apk add --no-cache ca-certificates
COPY --from=build /out/file-resource /opt/resource/file-resource
RUN ln -s /opt/resource/file-resource /opt/resource/check \
 && ln -s /opt/resource/file-resource /opt/resource/in \
 && ln -s /opt/resource/file-resource /opt/resource/out
