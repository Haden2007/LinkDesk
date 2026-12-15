FROM golang:1-alpine AS build
WORKDIR /build
COPY signal_server.go hosted_signal.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/signal signal_server.go hosted_signal.go

FROM scratch
COPY --from=build /out/signal /signal
USER 1000:1000
ENV PORT=7860
EXPOSE 7860
ENTRYPOINT ["/signal"]
