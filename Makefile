.PHONY: deploy

# Build the image with Cloud Build and deploy both services; see README.md.
deploy:
	deploy/deploy.sh
