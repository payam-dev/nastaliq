
    .PHONY: run build docker docker-run tidy fmt test

    APP_NAME=server

    run:
		go run .

    build:
		CGO_ENABLED=0 go build -o $(APP_NAME) .

    tidy:
		go mod tidy

    fmt:
		go fmt ./...

    docker:
		docker build -t nastaliq-site:latest .

    docker-run:
		docker run --rm -p 8080:8080 -v $(PWD)/storage:/app/storage nastaliq-site:latest
