fn byte_len(text: &str) -> usize {
    text.len()
}

fn main() {
    let title = String::from("开始学习 Rust");
    let size = byte_len(&title);

    println!("{title}: {size} bytes");

    let owned_title = title;
    println!("移动后的值: {owned_title}");
}
