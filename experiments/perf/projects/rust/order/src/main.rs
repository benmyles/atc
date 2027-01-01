use pricing::{total, Item};

fn parse(line: String) -> Option<Item> {
    let (qty, price) = line.split_once(',')?;
    Some(Item {
        units: qty.parse().ok()?,
        cents: price.parse().ok()?,
    })
}

fn main() {
    let items = std::env::args()
        .skip(1)
        .map(parse)
        .collect::<Option<Vec<_>>>();
    match items.and_then(|lines| total(&lines)) {
        Some(amount) => println!("{amount}"),
        None => std::process::exit(1),
    }
}
