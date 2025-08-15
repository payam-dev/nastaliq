
FROM golang:1.22-alpine AS build
WORKDIR /app
COPY go.mod .
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOFLAGS=-buildvcs=false go build -o server .

FROM alpine:3.20
WORKDIR /app
COPY --from=build /app/server /app/server
COPY assets /app/assets
COPY web /app/web
COPY storage /app/storage
ENV PORT=8080
EXPOSE 8080
CMD ["/app/server"]
