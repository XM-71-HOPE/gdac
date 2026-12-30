---
title: Acknowledgments
description: The books, tools and communities that shaped GDAC and its documentation.
prev: false
next: false
---

One of the nicest things about learning Git was the point at which
we could predict what a command would do. We still knew very little
about how Git was implemented. We wanted someone reading the GDAC
Book to have that experience.

## Learning a tool

Thank you to the authors and contributors of
[The Rust Programming Language](https://doc.rust-lang.org/book/).
We kept coming back to the way a small example can carry an entire
chapter. Change one thing about a program and suddenly there's a good
reason to learn the next rule. In our case, sometimes that change is
a single GiB of VRAM.

[Pro Git](https://git-scm.com/book/en/v2) gave us a model for a book
you can read in order and return to months later with a very specific
question. In the chapter about choosing GPUs, you can follow the
story of a particularly noisy fan or skip straight to the table
that settles a placement tie.

## At the terminal

We owe a great deal to the people who have worked on
[Git's command line](https://git-scm.com/docs/git-help).
If you tried `gdac help submit` before looking it up, you've already
met one of their ideas here.

The [tldr pages](https://tldr.sh/) community showed us how useful a few
examples can be when you remember exactly what you want to do and
almost none of the flags.

Early discussions of GPU scheduling drew on `gpuq`. One idea in
particular stayed with us. Let the person submitting a job describe
the resources it needs and leave the choice of device to the scheduler.

## Building the documentation

Thank you to the maintainers of [Astro](https://astro.build/),
[Starlight](https://starlight.astro.build/) and [Pagefind](https://pagefind.app/).
Their work lets us write these chapters in the same repository as the
examples and give readers a searchable book.
