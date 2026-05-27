use std::io::{BufRead, BufReader, Write};
use std::net::TcpListener;

fn main() {
    let port = std::env::var("PORT").unwrap_or_else(|_| "8080".to_string());
    let addr = format!("0.0.0.0:{port}");
    let listener = TcpListener::bind(&addr).expect("bind failed");
    println!("Listening on :{port}");

    for stream in listener.incoming() {
        let Ok(mut stream) = stream else { continue };
        let mut reader = BufReader::new(stream.try_clone().unwrap());

        // Consume request headers
        let mut line = String::new();
        loop {
            line.clear();
            reader.read_line(&mut line).unwrap_or(0);
            if line == "\r\n" || line.is_empty() {
                break;
            }
        }

        let body = r#"{"message":"Hello from kube-fn Rust!"}"#;
        let response = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(),
            body
        );
        let _ = stream.write_all(response.as_bytes());
    }
}
