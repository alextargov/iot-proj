# Stage 1: Build the Angular app with caching
FROM --platform=$BUILDPLATFORM node:22-alpine AS build

# Set working directory inside the container
WORKDIR /app

# Install dependencies separately to improve layer caching
COPY package*.json ./

# Build tools are needed to compile Angular; retain reproducible lockfile installs.
RUN npm ci --legacy-peer-deps

# Now copy the rest of the application source code
COPY . .

# Build the Angular app in production mode (keeps only the necessary files)
RUN npm run build -- --configuration production

# Stage 2: Serve the Angular app using Nginx
FROM nginx:1.28-alpine

# Copy the built Angular app from Stage 1 to the Nginx document root
COPY --from=build /app/dist/dashboard/browser /usr/share/nginx/html

# Optionally, copy a custom Nginx configuration (if needed)
COPY nginx.conf /etc/nginx/nginx.conf

# Expose the port Nginx will run on
EXPOSE 8080
USER 101:101

# Start Nginx server
ENTRYPOINT ["nginx"]
CMD ["-g", "daemon off;"]
