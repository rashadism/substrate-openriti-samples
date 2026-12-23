FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod main.go index.html ./
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /counter-ui .

FROM gcr.io/distroless/static:nonroot
COPY --from=build /counter-ui /counter-ui
ENTRYPOINT ["/counter-ui"]
