exports.format = (currency, cents) => currency + " " + (cents / 100).toFixed(2);
