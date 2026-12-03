FROM node:22-alpine AS build

ARG APP_DIR
ARG VITE_API_BASE_URL
ARG VITE_NYLEPAY_BUSINESS_URL

WORKDIR /app
COPY ${APP_DIR}/package.json ${APP_DIR}/package-lock.json ./
RUN npm ci
COPY ${APP_DIR}/ ./
ENV VITE_API_BASE_URL=${VITE_API_BASE_URL}
ENV VITE_NYLEPAY_BUSINESS_URL=${VITE_NYLEPAY_BUSINESS_URL}
RUN npm run build

FROM nginx:alpine
COPY docker/nginx-spa.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
