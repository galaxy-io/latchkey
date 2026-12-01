# syntax=docker/dockerfile:1
FROM gcr.io/distroless/static:nonroot

# The binary is built outside the image, once for each architecture.
ARG TARGETARCH
COPY bin/latchkey/server-${TARGETARCH} /app

EXPOSE 8080
USER 65532:65532

ENTRYPOINT ["/app"]
