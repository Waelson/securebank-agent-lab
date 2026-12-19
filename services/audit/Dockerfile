FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/server /server
# Pasta do log, gravável pelo usuário nonroot (o volume herda o dono).
COPY --from=build --chown=65532:65532 /out/data /data
EXPOSE 8085
USER nonroot:nonroot
ENTRYPOINT ["/server"]
