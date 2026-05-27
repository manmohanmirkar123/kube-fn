package io.kubefn;

import com.sun.net.httpserver.*;
import java.io.*;
import java.net.InetSocketAddress;

public class Handler {
    public static void main(String[] args) throws Exception {
        int port = Integer.parseInt(System.getenv().getOrDefault("PORT", "8080"));
        HttpServer server = HttpServer.create(new InetSocketAddress(port), 0);
        server.createContext("/healthz", ex -> {
            byte[] body = "{\"status\":\"ok\"}".getBytes();
            ex.getResponseHeaders().set("Content-Type", "application/json");
            ex.sendResponseHeaders(200, body.length);
            ex.getResponseBody().write(body);
            ex.close();
        });
        server.createContext("/", ex -> {
            byte[] body = ("{\"message\":\"Hello from kube-fn Java!\",\"method\":\""
                + ex.getRequestMethod() + "\"}").getBytes();
            ex.getResponseHeaders().set("Content-Type", "application/json");
            ex.sendResponseHeaders(200, body.length);
            ex.getResponseBody().write(body);
            ex.close();
        });
        server.start();
        System.out.println("Listening on :" + port);
    }
}

