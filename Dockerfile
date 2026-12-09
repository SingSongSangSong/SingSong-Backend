FROM golang:1.26.12 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
RUN go install github.com/swaggo/swag/cmd/swag@v1.16.3
COPY . .
RUN swag init -g main.go -o docs
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /server .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /server /server
EXPOSE 8080
# `docker run IMAGE chart` / k8s args: ["chart"] 로 차트 잡을 돌린다.
ENTRYPOINT ["/server"]
