// Prints what LLVM knows of instructions: a second description of the operands and implicit
// registers, to compare the tables with. It reads one instruction a line, "att" or "intel" and a tab
// before each, and writes for each that it can assemble:
//
//   text <tab> opcode <tab> operands <tab> implicit registers <tab> properties
//
// An operand is d (written), u (read) or du (both), and the register or "mem" or "imm".
#include "llvm/MC/MCAsmInfo.h"
#include "llvm/MC/MCContext.h"
#include "llvm/MC/MCInst.h"
#include "llvm/MC/MCInstrInfo.h"
#include "llvm/MC/MCObjectFileInfo.h"
#include "llvm/MC/MCParser/MCAsmLexer.h"
#include "llvm/MC/MCParser/MCAsmParser.h"
#include "llvm/MC/MCParser/MCTargetAsmParser.h"
#include "llvm/MC/MCRegisterInfo.h"
#include "llvm/MC/MCStreamer.h"
#include "llvm/MC/MCSubtargetInfo.h"
#include "llvm/MC/TargetRegistry.h"
#include "llvm/Support/SourceMgr.h"
#include "llvm/Support/TargetSelect.h"
#include <iostream>
#include <memory>
#include <string>
#include <vector>

using namespace llvm;

namespace {

struct Keeper : MCStreamer {
    std::vector<MCInst> found;
    explicit Keeper(MCContext &c) : MCStreamer(c) {}
    void emitInstruction(const MCInst &i, const MCSubtargetInfo &) override { found.push_back(i); }
    bool emitSymbolAttribute(MCSymbol *, MCSymbolAttr) override { return true; }
    void emitCommonSymbol(MCSymbol *, uint64_t, unsigned) override {}
    void emitZerofill(MCSection *, MCSymbol *, uint64_t, unsigned, SMLoc) override {}
};

void ignore(const SMDiagnostic &, void *) {}

} // namespace

int main() {
    LLVMInitializeX86TargetInfo();
    LLVMInitializeX86Target();
    LLVMInitializeX86TargetMC();
    LLVMInitializeX86AsmParser();
    const Triple triple("x86_64-unknown-linux-gnu");
    std::string error;
    const Target *target = TargetRegistry::lookupTarget(triple.str(), error);
    if (!target) {
        std::cerr << error << "\n";
        return 1;
    }
    MCTargetOptions options;
    std::unique_ptr<MCRegisterInfo> registers(target->createMCRegInfo(triple.str()));
    std::unique_ptr<MCAsmInfo> info(target->createMCAsmInfo(*registers, triple.str(), options));
    std::unique_ptr<MCInstrInfo> instructions(target->createMCInstrInfo());
    std::unique_ptr<MCSubtargetInfo> subtarget(target->createMCSubtargetInfo(triple.str(), "", ""));

    std::string line;
    while (std::getline(std::cin, line)) {
        size_t tab = line.find('\t');
        std::string text = line.substr(tab + 1);
        bool intel = line.substr(0, tab) == "intel";
        std::string source = (intel ? ".intel_syntax noprefix\n" : ".att_syntax prefix\n") + text + "\n";
        SourceMgr sources;
        sources.setDiagHandler(ignore);
        sources.AddNewSourceBuffer(MemoryBuffer::getMemBufferCopy(source), SMLoc());
        MCContext context(triple, info.get(), registers.get(), subtarget.get(), &sources);
        std::unique_ptr<MCObjectFileInfo> files(target->createMCObjectFileInfo(context, false));
        context.setObjectFileInfo(files.get());
        Keeper keeper(context);
        std::unique_ptr<MCAsmParser> parser(createMCAsmParser(sources, context, keeper, *info));
        std::unique_ptr<MCTargetAsmParser> x86(target->createMCAsmParser(*subtarget, *parser, *instructions, options));
        parser->setTargetParser(*x86);
        if (parser->Run(false) || keeper.found.empty())
            continue;
        const MCInst &inst = keeper.found.back(); // a prefix may be an instruction of its own
        const MCInstrDesc &d = instructions->get(inst.getOpcode());
        std::cout << text << "\t" << instructions->getName(inst.getOpcode()).str() << "\t";
        std::vector<bool> read(d.getNumOperands()), skip(d.getNumOperands());
        for (unsigned i = d.getNumDefs(); i < d.getNumOperands(); i++) {
            read[i] = true;
            int tied = d.getOperandConstraint(i, MCOI::TIED_TO);
            if (tied >= 0)
                read[tied] = skip[i] = true;
        }
        const char *space = "";
        for (unsigned i = 0; i < d.getNumOperands() && i < inst.getNumOperands(); i++) {
            const MCOperandInfo &o = d.OpInfo[i];
            if (skip[i])
                continue;
            std::cout << space << (i < d.getNumDefs() ? "d" : "") << (read[i] ? "u" : "") << ":";
            space = " ";
            if (o.OperandType == MCOI::OPERAND_MEMORY) {
                std::cout << "mem";
                unsigned end = i;
                while (end < i + 5 && end < inst.getNumOperands() && end < d.getNumOperands() &&
                       d.OpInfo[end].OperandType == MCOI::OPERAND_MEMORY)
                    end++;
                for (unsigned part = i; part < end; part++) {
                    const MCOperand &p = inst.getOperand(part);
                    if (p.isReg() && p.getReg())
                        std::cout << "," << registers->getName(p.getReg());
                }
                i = end - 1;
            } else if (inst.getOperand(i).isReg()) {
                unsigned r = inst.getOperand(i).getReg();
                std::cout << (r ? registers->getName(r) : "none");
            } else {
                std::cout << "imm";
            }
        }
        std::cout << "\t";
        space = "";
        for (const MCPhysReg *r = d.getImplicitDefs(); r && *r; r++, space = " ")
            std::cout << space << "d:" << registers->getName(*r);
        for (const MCPhysReg *r = d.getImplicitUses(); r && *r; r++, space = " ")
            std::cout << space << "u:" << registers->getName(*r);
        std::cout << "\t" << (d.mayLoad() ? "load " : "") << (d.mayStore() ? "store " : "")
                  << (d.hasUnmodeledSideEffects() ? "effects " : "") << (d.isCall() ? "call " : "")
                  << (d.isReturn() ? "return " : "") << (d.isBranch() ? "branch " : "") << "\n";
    }
}
