FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod main.go index.html ./
RUN CGO_ENABLED=0 GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /echo .

FROM gcr.io/distroless/static:nonroot AS ui
COPY --from=build /echo /echo
ENTRYPOINT ["/echo"]

FROM ui AS agent
# Agent Substrate sends plain requests to port 80.
USER 0:0
ENTRYPOINT ["/echo", "agent"]
