package nova

// Register addresses, from NovaLCT's AddressMapping
// (Nova.Equipment.Protocol.TGProtocol) unless noted otherwise.
const (
	// Controller (sender, deviceType 0)
	regModelID        uint32 = 0x00000002 // ControllerModelIdAddr, 2 bytes (== NSCardType)
	regSerialNumber   uint32 = 0x00000016 // ControllerProcessor.ReadEquipmentType, 8 bytes
	regSenderName     uint32 = 0x14000000 // ControllerProcessor.ReadEquipmentType, 88 bytes
	regSenderMCUVer   uint32 = 0x04000004 // Sender_McuProgramEditionAddr, 4 bytes
	regSenderFPGAVer  uint32 = 0x04100004 // Sender_FPGAProgramEditionAddr, 4 bytes
	regCardCountStart uint32 = 0x02800000 // ScanCardCountOfSenderAddr, write 0x01 to trigger
	regCardCountRead  uint32 = 0x02800010 // ReadScanCardCountOfSenderAddr, 19 bytes

	// Receiving card (scanner, deviceType 1)
	regCardModelID  uint32 = 0x00000000 // ScanCardModleAddr, 2 bytes
	regCardFPGAVer  uint32 = 0x08000004 // Scanner_FPGAProgramEditionAddr, 4 bytes
	regCardMCUVer   uint32 = 0x09000004 // Scanner_McuProgramEditionAddr, 4 bytes
	regCardStatus   uint32 = 0x0A000000 // Scanner_ScanCardAllStatusAddr, 4 bytes
	regBrightness   uint32 = 0x02000001 // GlobalBrightnessAddr, 1 byte (0-255)
	regRedBright    uint32 = 0x02000002 // RedBrightnessAddr, 1 byte
	regGreenBright  uint32 = 0x02000003 // GreenBrightnessAddr, 1 byte
	regBlueBright   uint32 = 0x02000004 // BlueBrightnessAddr, 1 byte
	regSelfTestMode uint32 = 0x02000101 // SelfTestModeAddr, 1 byte (TestMode enum)
	regKillMode     uint32 = 0x02000100 // KillModeAddr, 0 normal / 0xFF black
	regLockMode     uint32 = 0x02000102 // LockModeAddr, 0 normal / 0xFF freeze

	// ReadVisionInfo.sendType / sendAddress (controller)
	regVersionWay        uint32 = 0x0000001F // 1 byte; 0x55 = new version block
	regSenderVersionInfo uint32 = 0x18201000 // 256 bytes

	cardCountLen         = 19
	senderNameLen        = 88
	senderVersionInfoLen = 256
)
