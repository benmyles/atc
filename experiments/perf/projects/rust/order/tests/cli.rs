use std::process::Command;
use std::time::{SystemTime, UNIX_EPOCH};

#[test]
fn order_total() {
    let program = env!("CARGO_BIN_EXE_order");
    let output = Command::new(program)
        .args(["1,45", "3,6"])
        .output()
        .unwrap();
    assert!(output.status.success());
    assert_eq!(output.stdout, b"63\n");
    for invalid in ["1", "0,5", "-1,4", "2,18446744073709551615"] {
        let status = Command::new(program).arg(invalid).status().unwrap();
        assert_eq!(status.code(), Some(1));
    }
    // The profiling harness checks for a distinct marker on every verification.
    let timestamp = SystemTime::now().duration_since(UNIX_EPOCH).unwrap();
    println!("order-tested-{}", timestamp.as_nanos());
}
