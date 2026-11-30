FROM golang:1.27.1-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/web ./cmd/web
RUN CGO_ENABLED=0 go build -trimpath -o /out/migrate ./cmd/migrate

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/web /app/bin/web
COPY --from=build /out/migrate /app/bin/migrate
COPY migrations /app/migrations
COPY web/templates /app/web/templates
COPY web/static /app/web/static
EXPOSE 8080
USER nonroot:nonroot
CMD ["/app/bin/web"]
