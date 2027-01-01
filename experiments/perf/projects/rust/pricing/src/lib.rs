use std::num::NonZeroU32;

#[derive(Clone, Copy)]
pub struct Item {
    pub units: NonZeroU32,
    pub cents: u64,
}

pub fn total(items: &[Item]) -> Option<u64> {
    items.iter().try_fold(0_u64, |sum, item| {
        let value = item.cents.checked_mul(u64::from(item.units.get()))?;
        sum.checked_add(value)
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn no_wraparound() {
        let item = Item {
            units: NonZeroU32::MIN,
            cents: u64::MAX,
        };
        assert_eq!(total(&[item]), Some(u64::MAX));
        assert_eq!(total(&[item, item]), None);
        assert_eq!(total(&[]), Some(0));
    }
}
