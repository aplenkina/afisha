FROM golang:1.24-alpine

WORKDIR /app-go

COPY app-go/go.mod app-go/go.sum ./

RUN go mod download

COPY app-go/. .

RUN go build -o main .

# BezKassira omits the Root YE cross-certificate issued by ISRG Root X2.
ADD --checksum=sha256:2681e97e939cab7cde4fad1dc733fc7c99e39a203190e8f298e1c02ab431b1e9 https://letsencrypt.org/certs/gen-y/root-ye-by-x2.pem /tmp/root-ye.pem
RUN cat /tmp/root-ye.pem >> /etc/ssl/certs/ca-certificates.crt && rm /tmp/root-ye.pem

EXPOSE 8080

CMD ["./main"]