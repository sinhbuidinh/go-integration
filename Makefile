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

.PHONY: migrate-up migrate-down migrate-version integration-test
migrate-up:
	docker compose run --rm api sh -c 'migrate -path migrations -database "$$DATABASE_URL" up'
migrate-down:
	docker compose run --rm api sh -c 'migrate -path migrations -database "$$DATABASE_URL" down 1'
migrate-version:
	docker compose run --rm api sh -c 'migrate -path migrations -database "$$DATABASE_URL" version'
integration-test:
	docker compose run --rm -e TEST_POSTGRES=1 api go test -count=1 ./...
