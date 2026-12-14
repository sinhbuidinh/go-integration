.PHONY: up down logs shell test race fmt vet

up:
	docker compose up -d --build --wait

down:
	docker compose down

logs:
	docker compose logs -f

shell:
	docker compose exec api sh

test:
	docker compose run --rm --no-deps api go test ./...

race:
	docker compose run --rm --no-deps api go test -race ./...

fmt:
	docker compose run --rm --no-deps api gofmt -w cmd internal

vet:
	docker compose run --rm --no-deps api go vet ./...
