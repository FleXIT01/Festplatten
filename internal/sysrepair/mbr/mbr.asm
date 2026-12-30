; Startcode für den ersten Sektor (MBR): sucht die aktive Partition und startet ihren ersten Sektor.
; Bauen: nasm -f bin -o mbr.bin mbr.asm
bits 16
org 0x600
	cli
	xor ax, ax
	mov ss, ax
	mov sp, 0x7C00
	mov ds, ax
	mov es, ax
	sti
	cld
	mov si, 0x7C00
	mov di, 0x600
	mov cx, 256
	rep movsw
	jmp 0:start
start:
	mov si, 0x7BE
	mov cx, 4
search:
	cmp byte [si], 0x80
	je found
	add si, 16
	loop search
	mov si, none
	jmp fail
found:
	mov [drive], dl
	mov eax, [si+8]
	mov [lba], eax
	push si
	mov bp, 3
read:
	mov ah, 0x42
	mov dl, [drive]
	mov si, packet
	int 0x13
	jnc loaded
	pop si			; altes BIOS: über Zylinder, Kopf und Sektor
	push si
	mov ax, 0x0201
	mov bx, 0x7C00
	mov cx, [si+2]
	mov dh, [si+1]
	mov dl, [drive]
	int 0x13
	jnc loaded
	xor ah, ah
	mov dl, [drive]
	int 0x13
	dec bp
	jnz read
	mov si, bad
	jmp fail
loaded:
	pop si
	cmp word [0x7DFE], 0xAA55
	jne empty
	mov dl, [drive]
	jmp 0:0x7C00
empty:
	mov si, nosys
fail:
	lodsb
	test al, al
	jz halt
	mov ah, 0x0E
	mov bx, 7
	int 0x10
	jmp fail
halt:
	hlt
	jmp halt
none:	db "No active partition", 0
bad:	db "Disk read error", 0
nosys:	db "Missing operating system", 0
drive:	db 0
align 4
packet:	db 16, 0
	dw 1, 0x7C00, 0
lba:	dq 0
	times 440-($-$$) db 0
