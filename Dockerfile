FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /partigo .

FROM alpine:3.20
RUN addgroup -S partigo && adduser -S -G partigo -H partigo \
    && mkdir -p /data && chown partigo:partigo /data
WORKDIR /data
COPY --from=build /partigo /usr/local/bin/partigo
USER partigo
EXPOSE 8080
ENTRYPOINT ["partigo", "-addr", ":8080", "-db", "/data/partigo.db"]
