FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /ragserver ./cmd/ragserver

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /ragserver /usr/local/bin/ragserver
EXPOSE 8080
ENTRYPOINT ["ragserver"]
CMD ["serve"]
